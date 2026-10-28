// Package mailqueue retries bulk mails (invoices, campaigns) that failed with a
// temporary SMTP error such as a provider rate limit or exhausted quota.
package mailqueue

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

const (
	tickInterval = time.Minute
	// Pause between messages — stays under typical provider limits (Resend: 2 req/s).
	sendInterval = 600 * time.Millisecond
	maxAge       = 7 * 24 * time.Hour
	batchSize    = 100
)

type Sender struct {
	outbox    *repository.EmailOutboxRepository
	eegRepo   *repository.EEGRepository
	invRepo   *repository.InvoiceRepository
	campaigns *repository.MemberEmailRepository
	emailLog  *repository.EmailLogRepository
}

func NewSender(outbox *repository.EmailOutboxRepository, eegRepo *repository.EEGRepository, invRepo *repository.InvoiceRepository, campaigns *repository.MemberEmailRepository, emailLog *repository.EmailLogRepository) *Sender {
	return &Sender{outbox: outbox, eegRepo: eegRepo, invRepo: invRepo, campaigns: campaigns, emailLog: emailLog}
}

// Run processes due messages once a minute until ctx is cancelled.
func (s *Sender) Run(ctx context.Context) {
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

func (s *Sender) tick(ctx context.Context) {
	eegs, err := s.outbox.DueEEGs(ctx)
	if err != nil {
		slog.Warn("mailqueue: list due EEGs", "error", err)
		return
	}
	for _, id := range eegs {
		if ctx.Err() != nil {
			return
		}
		s.processEEG(ctx, id)
	}
}

func (s *Sender) processEEG(ctx context.Context, eegID uuid.UUID) {
	eeg, err := s.eegRepo.GetByIDInternal(ctx, eegID)
	if err != nil {
		slog.Warn("mailqueue: load EEG", "eeg_id", eegID, "error", err)
		return
	}
	cfg := invoice.SMTPConfig{Host: eeg.SMTPHost, From: eeg.SMTPFrom, Username: eeg.SMTPUser, Password: eeg.SMTPPassword}

	for {
		items, err := s.outbox.ListDue(ctx, eegID, batchSize)
		if err != nil || len(items) == 0 {
			return
		}
		for i := range items {
			if ctx.Err() != nil {
				return
			}
			it := &items[i]
			if time.Since(it.CreatedAt) > maxAge {
				s.finish(ctx, it, "failed", "Versand nach 7 Tagen aufgegeben: "+it.LastError)
				continue
			}
			err := invoice.SendRaw(cfg, it.ToAddress, it.Msg)
			switch {
			case err == nil:
				s.finish(ctx, it, "sent", "")
			case invoice.IsRetryableSendError(err):
				wait := repository.Backoff(it.Attempts + 1)
				slog.Warn("mailqueue: temporary error, pausing EEG", "eeg_id", eegID, "wait", wait, "error", err)
				_ = s.outbox.PauseEEG(ctx, eegID, &it.ID, time.Now().Add(wait), err.Error())
				return
			default:
				s.finish(ctx, it, "failed", err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(sendInterval):
			}
		}
	}
}

func (s *Sender) finish(ctx context.Context, it *repository.OutboxItem, status, errMsg string) {
	if err := s.outbox.Finish(ctx, it.ID, status, errMsg); err != nil {
		slog.Warn("mailqueue: finish", "id", it.ID, "error", err)
	}
	s.emailLog.Log(ctx, domain.EmailLogEntry{
		EegID: it.EegID, EmailType: it.EmailType, ToAddress: it.ToAddress, Subject: it.Subject,
		Status: status, ErrorMsg: errMsg, MemberID: it.MemberID, InvoiceID: it.InvoiceID,
	})
	if status != "sent" {
		return
	}
	if it.InvoiceID != nil {
		if err := s.invRepo.MarkSent(ctx, *it.InvoiceID); err != nil {
			slog.Warn("mailqueue: mark invoice sent", "invoice_id", *it.InvoiceID, "error", err)
		}
	}
	if it.CampaignID != nil {
		if err := s.campaigns.IncrementRecipientCount(ctx, *it.CampaignID); err != nil {
			slog.Warn("mailqueue: campaign count", "campaign_id", *it.CampaignID, "error", err)
		}
	}
}
