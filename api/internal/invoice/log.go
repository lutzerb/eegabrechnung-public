package invoice

import (
	"context"
	"net/smtp"
	"strings"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
)

// EmailLogger is implemented by repository.EmailLogRepository.
type EmailLogger interface {
	Log(ctx context.Context, e domain.EmailLogEntry)
}

// SendLogged sends an email via smtp and records the attempt in the email log.
// eegID, emailType, subject, memberID, and invoiceID are metadata for the log entry.
func SendLogged(
	ctx context.Context,
	logger EmailLogger,
	cfg SMTPConfig,
	eegID uuid.UUID,
	emailType string,
	to string,
	subject string,
	memberID *uuid.UUID,
	invoiceID *uuid.UUID,
	msgBytes []byte,
) error {
	sendErr := SendRaw(cfg, to, msgBytes)

	entry := domain.EmailLogEntry{
		EegID:     eegID,
		EmailType: emailType,
		ToAddress: to,
		Subject:   subject,
		MemberID:  memberID,
		InvoiceID: invoiceID,
	}
	if sendErr != nil {
		entry.Status = "failed"
		entry.ErrorMsg = sendErr.Error()
	} else {
		entry.Status = "sent"
	}
	logger.Log(ctx, entry)

	return sendErr
}

// SendRaw sends one message via SMTP without writing to the email log. Callers
// that may defer a message to the outbox (see mailqueue) log the outcome
// themselves, so a temporary failure isn't logged as "failed" before the retry.
func SendRaw(cfg SMTPConfig, to string, msgBytes []byte) error {
	auth, err := cfg.smtpAuth()
	if err != nil {
		return err
	}
	err = smtp.SendMail(cfg.Host, auth, cfg.From, []string{to}, msgBytes)
	if err != nil && cfg.OAuth != nil && strings.HasPrefix(err.Error(), "535") {
		ForgetMicrosoftToken(*cfg.OAuth) // rejected login: don't keep reusing a possibly stale token
	}
	return err
}
