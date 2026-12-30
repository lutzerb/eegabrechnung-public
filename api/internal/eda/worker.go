// Package eda implements the EDA worker for Austrian Marktkommunikation (MaKo)
// XML message exchange with edanet.at.
package eda

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/eda/responsecodes"
	"github.com/lutzerb/eegabrechnung/internal/eda/transport"
	"github.com/lutzerb/eegabrechnung/internal/eda/types"
	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
	invoicepkg "github.com/lutzerb/eegabrechnung/internal/invoice"
	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// viennaLoc is the Austrian timezone used for EDA date comparisons.
var viennaLoc = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		loc = time.FixedZone("CET", 3600)
	}
	return loc
}()

// Worker polls inbound messages and processes outbound EDA jobs.
type Worker struct {
	db               *pgxpool.Pool
	transport        types.Transport // used for FILE and PONTON modes
	// ponton is the shared PONTON X/P transport in MAIL mode ("hybrid"): EEGs whose
	// eegs.eda_transport is PONTON send and receive through it, all others keep
	// using their own edanet mailbox. nil = no Messenger configured.
	ponton           types.Transport
	transportMode    string
	encKey           []byte // AES-256 key for decrypting per-EEG credentials
	pollInterval     time.Duration
	log              *slog.Logger
	meterPointRepo   *repository.MeterPointRepository
	memberRepo       *repository.MemberRepository
	readingRepo      *repository.ReadingRepository
	eegRepo          *repository.EEGRepository
	edaMsgRepo       *repository.EDAMessageRepository
	edaProcRepo      *repository.EDAProcessRepository
	edaErrorRepo     *repository.EDAErrorRepository
	workerStatusRepo *repository.EDAWorkerStatusRepository
	onboardingRepo   *repository.OnboardingRepository
	emailLogRepo     *repository.EmailLogRepository
	participationRepo *repository.ParticipationRepository

	// polling prevents the ticker-driven poll() and the manual /eda/poll-now
	// endpoint (PollOnce) from running two overlapping poll cycles.
	polling atomic.Bool

	// smtpRateMu guards smtpNextSendAt, a per-account (host+user) reservation of
	// the next allowed SMTP send time — see reserveSMTPSlot. This paces sends that
	// share edanet.at credentials (e.g. two EEGs on one Marktpartner account) so
	// concurrent/back-to-back sends can't hit the same account without spacing.
	smtpRateMu     sync.Mutex
	smtpNextSendAt map[string]time.Time
}

// WithPonton enables hybrid operation in MAIL mode: EEGs switched to the PONTON
// transport (eegs.eda_transport) use tr, everyone else stays on e-mail.
func (w *Worker) WithPonton(tr types.Transport) *Worker {
	w.ponton = tr
	return w
}

// NewWorker creates a Worker. pollInterval controls how often the transport
// is checked for new inbound messages. transportMode is stored for status reporting.
// For MAIL mode, tr may be nil — per-EEG MailTransports are created dynamically from DB credentials.
// encKey is the AES-256 key used to decrypt per-EEG credentials from the DB.
func NewWorker(db *pgxpool.Pool, tr types.Transport, transportMode string, encKey []byte, pollInterval time.Duration, log *slog.Logger) *Worker {
	return &Worker{
		db:               db,
		transport:        tr,
		transportMode:    transportMode,
		encKey:           encKey,
		pollInterval:     pollInterval,
		log:              log,
		meterPointRepo:   repository.NewMeterPointRepository(db),
		memberRepo:       repository.NewMemberRepository(db),
		readingRepo:      repository.NewReadingRepository(db),
		eegRepo:          repository.NewEEGRepository(db, encKey),
		edaMsgRepo:       repository.NewEDAMessageRepository(db),
		edaProcRepo:      repository.NewEDAProcessRepository(db),
		edaErrorRepo:     repository.NewEDAErrorRepository(db),
		workerStatusRepo: repository.NewEDAWorkerStatusRepository(db),
		onboardingRepo:   repository.NewOnboardingRepository(db),
		emailLogRepo:     repository.NewEmailLogRepository(db),
		participationRepo: repository.NewParticipationRepository(db),
		smtpNextSendAt:   map[string]time.Time{},
	}
}

// Run starts the polling loop. It blocks until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	w.log.Info("EDA worker starting", "poll_interval", w.pollInterval)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	// Run once immediately, then tick.
	w.poll(ctx)

	for {
		select {
		case <-ctx.Done():
			w.log.Info("EDA worker stopping")
			return ctx.Err()
		case <-ticker.C:
			w.poll(ctx)
		}
	}
}

// PollOnce triggers a single poll cycle immediately. Used by the manual poll endpoint.
func (w *Worker) PollOnce(ctx context.Context) {
	w.poll(ctx)
}

// reprocessPendingCRMsgs picks up DATEN_CRMSG messages stored in eda_messages with
// status 'pending' and processes them. Used on startup to handle messages that were
// stored but not yet processed (e.g. after a restart or a manual status reset).
func (w *Worker) reprocessPendingCRMsgs(ctx context.Context) {
	pending, err := w.edaMsgRepo.FetchPendingCRMsgs(ctx)
	if err != nil {
		w.log.Error("reprocess: failed to fetch pending CR_MSGs", "error", err)
		return
	}
	if len(pending) == 0 {
		return
	}
	w.log.Info("reprocessing pending DATEN_CRMSG messages", "count", len(pending))
	for _, pm := range pending {
		msg := &types.Message{
			Process:    types.ProcessCRMsg,
			XMLPayload: pm.Body,
		}
		eegID, err := w.processCRMsg(ctx, pm.ID, msg)
		if err != nil {
			w.log.Error("reprocess: CR_MSG failed", "id", pm.ID, "error", err)
			if markErr := w.edaMsgRepo.MarkError(ctx, pm.ID, err.Error()); markErr != nil {
				w.log.Warn("reprocess: failed to mark error", "id", pm.ID, "error", markErr)
			}
			continue
		}
		if eegID != uuid.Nil {
			if updateErr := w.edaMsgRepo.UpdateEegID(ctx, pm.ID, eegID); updateErr != nil {
				w.log.Warn("reprocess: failed to set eeg_id", "id", pm.ID, "error", updateErr)
			}
		}
		if markErr := w.edaMsgRepo.MarkProcessed(ctx, pm.ID); markErr != nil {
			w.log.Warn("reprocess: failed to mark processed", "id", pm.ID, "error", markErr)
		}
	}
	w.log.Info("reprocessing pending DATEN_CRMSG messages done", "count", len(pending))
}

// poll performs one iteration: receive inbound messages and process outbound jobs.
// Guarded against overlapping with itself, since Run's ticker and the manual
// /eda/poll-now endpoint (PollOnce) both call this and aren't otherwise synchronized.
func (w *Worker) poll(ctx context.Context) {
	if !w.polling.CompareAndSwap(false, true) {
		w.log.Warn("poll already in progress — skipping this cycle")
		return
	}
	defer w.polling.Store(false)

	var pollErr string

	// Process any DATEN_CRMSG messages that are pending in the DB (e.g. from a restart).
	w.reprocessPendingCRMsgs(ctx)

	// Run receiveInbound in a goroutine with a hard 120s deadline so a stuck IMAP
	// connection (where even c.Close() blocks) cannot freeze the worker loop.
	inboundCtx, inboundCancel := context.WithTimeout(ctx, 120*time.Second)
	defer inboundCancel()
	type inboundResult struct{ err error }
	ch := make(chan inboundResult, 1)
	go func() {
		ch <- inboundResult{w.receiveInbound(inboundCtx)}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			w.log.Error("inbound poll error", "error", r.err)
			pollErr = r.err.Error()
		}
	case <-inboundCtx.Done():
		w.log.Warn("inbound poll timed out after 120s — skipping to outbound")
		pollErr = "inbound poll timeout"
	}
	if err := w.processOutbound(ctx); err != nil {
		w.log.Error("outbound processing error", "error", err)
		if pollErr == "" {
			pollErr = err.Error()
		}
	}
	// Update worker status in DB (best-effort).
	now := time.Now().UTC()
	_ = w.workerStatusRepo.Upsert(ctx, &domain.EDAWorkerStatus{
		TransportMode: w.transportMode,
		LastPollAt:    &now,
		LastError:     pollErr,
	})
}

// receiveInbound fetches messages from the transport, stores them in the DB,
// deduplicates, sends ebMS 2.0 Acks, and routes by message type.
// For MAIL mode, it polls each EEG's individual IMAP mailbox.
func (w *Worker) receiveInbound(ctx context.Context) error {
	if w.transportMode == "MAIL" {
		err := w.receiveInboundPerEEG(ctx)
		if w.ponton != nil {
			// The Messenger is polled independently of the mailboxes: a failing IMAP
			// account must not hold back Ponton documents and vice versa.
			if perr := w.receiveInboundPonton(ctx); perr != nil {
				w.log.Error("ponton inbound poll failed", "error", perr)
				if err == nil {
					err = perr
				}
			}
		}
		return err
	}
	msgs, err := w.transport.Poll(ctx)
	if err != nil {
		return fmt.Errorf("transport.Poll: %w", err)
	}
	return w.processInboundMessages(ctx, msgs)
}

// receiveInboundPonton drains the shared Messenger and processes what arrived.
func (w *Worker) receiveInboundPonton(ctx context.Context) error {
	// Only talk to the Messenger once at least one EEG actually uses it, so a
	// configured-but-unused (or stale) EDA_PONTON_URL causes no traffic or errors.
	ids, err := w.eegRepo.PontonMarktpartnerIDs(ctx)
	if err != nil {
		return fmt.Errorf("list ponton EEGs: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	msgs, err := w.ponton.Poll(ctx)
	if err != nil {
		return fmt.Errorf("ponton Poll: %w", err)
	}
	return w.processInboundMessages(ctx, msgs)
}

// maxConcurrentIMAPPolls bounds how many distinct mailboxes are polled in parallel
// per poll cycle, so one slow/stuck EEG's IMAP session can't starve the others out
// of the shared inbound time budget (see poll()'s 120s inboundCtx).
const maxConcurrentIMAPPolls = 4

// mailCredKey identifies a physical mailbox by its decrypted IMAP credentials.
// Two EEGs configured with byte-identical credentials (e.g. two GEA communities
// sharing one edanet.at Marktpartner account) resolve to the same key.
type mailCredKey struct{ host, user, password string }

// groupEEGsByIMAPCredentials groups EEGs that share byte-identical decrypted IMAP
// credentials so the worker polls each physical mailbox exactly once per cycle
// instead of once per EEG. This is safe because inbound message routing is always
// content-based (ConversationID / GemeinschaftID lookups) — never derived from
// "which EEG's poll fetched it" — so which EEG in a group happens to be used to
// build the transport config doesn't affect correctness.
func groupEEGsByIMAPCredentials(eegs []*domain.EEG) [][]*domain.EEG {
	groups := map[mailCredKey][]*domain.EEG{}
	var order []mailCredKey
	for _, eeg := range eegs {
		key := mailCredKey{eeg.EDAIMAPHost, eeg.EDAIMAPUser, eeg.EDAIMAPPassword}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], eeg)
	}
	result := make([][]*domain.EEG, 0, len(order))
	for _, k := range order {
		result = append(result, groups[k])
	}
	return result
}

// receiveInboundPerEEG polls each distinct IMAP mailbox in MAIL mode, with bounded
// concurrency across mailboxes. Errors for one mailbox are logged and swallowed,
// never propagated, so one broken mailbox can't abort polling for the others —
// this mirrors the previous sequential loop's fault-tolerant behavior exactly.
func (w *Worker) receiveInboundPerEEG(ctx context.Context) error {
	eegs, err := w.eegRepo.ListEEGsWithIMAPCredentials(ctx)
	if err != nil {
		return fmt.Errorf("ListEEGsWithIMAPCredentials: %w", err)
	}
	if len(eegs) == 0 {
		w.log.Debug("no EEGs with IMAP credentials configured")
		return nil
	}
	groups := groupEEGsByIMAPCredentials(eegs)

	sem := make(chan struct{}, maxConcurrentIMAPPolls)
	var wg sync.WaitGroup
	for _, group := range groups {
		group := group
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			w.pollMailboxGroup(ctx, group)
		}()
	}
	wg.Wait()
	return nil
}

// pollMailboxGroup polls one physical mailbox shared by all EEGs in group (using the
// first EEG's credentials, which are identical across the group by construction) and
// dispatches whatever it returns exactly as a single-EEG poll would.
func (w *Worker) pollMailboxGroup(ctx context.Context, group []*domain.EEG) {
	primary := group[0]
	cfg := transport.MailConfig{
		IMAPHost:     primary.EDAIMAPHost,
		IMAPUser:     primary.EDAIMAPUser,
		IMAPPassword: primary.EDAIMAPPassword,
		SMTPHost:     primary.EDASmtpHost,
		SMTPUser:     primary.EDASmtpUser,
		SMTPPassword: primary.EDASmtpPassword,
		SMTPFrom:     primary.EDASmtpFrom,
	}
	mt, err := transport.NewMailTransport(cfg, w.log)
	if err != nil {
		w.log.Warn("skipping mailbox group — MAIL transport not configured", "eeg_id", primary.ID, "eeg_name", primary.Name, "error", err)
		return
	}
	msgs, err := mt.Poll(ctx)
	if err != nil {
		w.log.Error("IMAP poll failed", "eeg_id", primary.ID, "eeg_name", primary.Name, "error", err)
		return
	}
	if len(msgs) == 0 {
		return
	}
	persisted := w.processInbound(ctx, msgs)

	// Only what is in the database is marked as \Seen. Everything else stays unread
	// in the mailbox and comes back with the next poll: a worker that is stopped,
	// loses the database or runs out of its time budget in the middle of a batch
	// loses no message. The marking itself must not depend on ctx, which may be
	// the very thing that ended the batch (shutdown, inbound deadline).
	if left := len(msgs) - len(persisted); left > 0 {
		w.log.Warn("inbound messages not stored — left unread for the next poll",
			"eeg_id", primary.ID, "eeg_name", primary.Name, "count", left)
	}
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := mt.MarkSeen(ackCtx, persisted); err != nil {
		// Harmless: they are fetched again and skipped as duplicates, then marked.
		w.log.Warn("failed to mark stored messages as seen — they will be fetched again and skipped as duplicates",
			"eeg_id", primary.ID, "eeg_name", primary.Name, "count", len(persisted), "error", err)
	}
}

// processInboundMessages handles a slice of inbound messages from any transport.
func (w *Worker) processInboundMessages(ctx context.Context, msgs []*types.Message) error {
	w.processInbound(ctx, msgs)
	return nil
}

// processInbound stores and routes inbound messages and returns the ones that are
// persisted: stored in eda_messages now, already there (duplicate), or — if the
// insert failed — at least recorded with their payload in eda_errors. A transport
// that can acknowledge per message (MAIL: \Seen) acknowledges exactly these.
// Whether the routing after the insert succeeded does not matter here: the
// message is in the database either way.
func (w *Worker) processInbound(ctx context.Context, msgs []*types.Message) []*types.Message {
	persisted := make([]*types.Message, 0, len(msgs))

	for _, msg := range msgs {
		// DUPL deduplication: skip if we already processed this MessageID.
		if msg.ID != "" {
			dup, dupErr := w.edaMsgRepo.ExistsByMessageID(ctx, msg.ID)
			if dupErr != nil {
				w.log.Warn("DUPL check failed", "message_id", msg.ID, "error", dupErr)
			} else if dup {
				w.log.Info("skipping duplicate inbound message", "message_id", msg.ID)
				persisted = append(persisted, msg)
				continue
			}
		}

		msgID, err := w.storeInboundMessage(ctx, msg)
		if err != nil {
			w.log.Error("failed to store inbound message",
				"message_id", msg.ID,
				"error", err,
			)
			// Not in eda_messages. If at least the dead-letter record with the
			// payload was written, the message may be acknowledged; if that failed
			// too (database unreachable, context ended), it must be delivered again.
			if recErr := w.recordError(ctx, nil, msg, err); recErr != nil {
				w.log.Warn("failed to persist EDA error record", "error", recErr)
			} else {
				persisted = append(persisted, msg)
			}
			continue
		}
		persisted = append(persisted, msg)

		switch {
		case msg.Process == ProcessCRMsg:
			eegID, err := w.processCRMsg(ctx, msgID, msg)
			if err != nil {
				w.log.Error("CR_MSG energy import failed",
					"message_id", msg.ID,
					"error", err,
				)
				var eegIDPtr *uuid.UUID
				if eegID != uuid.Nil {
					eegIDPtr = &eegID
					// Backfill eeg_id on the eda_messages row too, not just the
					// eda_errors dead-letter entry — otherwise a failed CR_MSG
					// import (e.g. GemeinschaftID resolved fine but the Zählpunkt
					// has no meter_point yet) shows up with a blank EEG column on
					// the Nachrichten tab even though we know which EEG it's for.
					if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
						w.log.Warn("failed to set eeg_id on failed CR_MSG", "id", msgID, "error", err)
					}
				}
				w.storeError(ctx, eegIDPtr, msg, err)
				continue
			}
			if eegID != uuid.Nil {
				if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
					w.log.Warn("failed to set eeg_id on CR_MSG", "id", msgID, "error", err)
				}
			}
			if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
				w.log.Warn("failed to mark CR_MSG as processed",
					"id", msgID,
					"error", err,
				)
			}
		case edaxml.IsCPDocument(msg.XMLPayload):
			eegID, err := w.processCPDocument(ctx, msgID, msg)
			if err != nil {
				w.log.Error("CPDocument processing failed",
					"message_id", msg.ID,
					"error", err,
				)
				w.storeError(ctx, nil, msg, err)
			} else {
				if eegID != uuid.Nil {
					if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
						w.log.Warn("failed to set eeg_id on CPDocument", "id", msgID, "error", err)
					}
				}
				if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
					w.log.Warn("failed to mark CPDocument as processed",
						"id", msgID,
						"error", err,
					)
				}
			}
		case edaxml.IsCMNotification(msg.XMLPayload):
			eegID, err := w.processCMNotification(ctx, msgID, msg)
			if err != nil {
				w.log.Error("CMNotification processing failed",
					"message_id", msg.ID,
					"error", err,
				)
				w.storeError(ctx, nil, msg, err)
			} else {
				if eegID != uuid.Nil {
					if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
						w.log.Warn("failed to set eeg_id on CMNotification", "id", msgID, "error", err)
					}
				}
				if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
					w.log.Warn("failed to mark CMNotification as processed",
						"id", msgID,
						"error", err,
					)
				}
			}
		case edaxml.IsECMPList(msg.XMLPayload):
			eegID, err := w.processECMPList(ctx, msgID, msg)
			if err != nil {
				w.log.Error("ECMPList processing failed",
					"message_id", msg.ID,
					"error", err,
				)
				w.storeError(ctx, nil, msg, err)
			} else {
				if eegID != uuid.Nil {
					if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
						w.log.Warn("failed to set eeg_id on ECMPList", "id", msgID, "error", err)
					}
				}
				if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
					w.log.Warn("failed to mark ECMPList as processed",
						"id", msgID,
						"error", err,
					)
				}
			}
		case msg.Process == "ANTWORT_PT":
			// CPNotification = edanet transport-level delivery confirmation.
			// ANTWORT_PT (code 70) = edanet received our ANFORDERUNG_PT and forwarded it.
			// ABLEHNUNG_PT (e.g. code 55) = edanet rejected our request — must mark process rejected.
			notif := edaxml.ParseCPNotification(msg.XMLPayload)
			w.log.Info("CPNotification received",
				"message_code", notif.MessageCode,
				"response_codes", notif.ResponseCodes,
				"conversation_id", notif.ConversationID,
			)
			// Reconstruct UUID from stripped ConversationId and look up the process.
			var notifEegID uuid.UUID
			var notifProc *domain.EDAProcess
			if notif.ConversationID != "" {
				convID := notif.ConversationID
				if len(convID) == 32 {
					convID = convID[:8] + "-" + convID[8:12] + "-" + convID[12:16] + "-" + convID[16:20] + "-" + convID[20:]
				}
				if proc, err := w.edaProcRepo.GetByConversationID(ctx, convID); err == nil {
					notifEegID = proc.EegID
					notifProc = proc
				}
			}
			if notifEegID != uuid.Nil {
				if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, notifEegID); err != nil {
					w.log.Warn("failed to set eeg_id on CPNotification", "id", msgID, "error", err)
				}
			}
			// Tag the message with the process it acknowledges so it shows up under
			// that process in the EDA-Prozesse "Nachrichten" accordion — otherwise it's
			// only ever visible in the flat message log even though we resolved it above.
			if notifProc != nil {
				if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, notifProc.ID); err != nil {
					w.log.Warn("failed to set eda_process_id on CPNotification", "id", msgID, "process_id", notifProc.ID, "error", err)
				}
				// Keep the answer's ResponseCodes on the process too (they used to end up only
				// in error_msg), so the UI and the operator mail can show what they mean.
				if err := w.edaProcRepo.UpdateResponseCodes(ctx, notifProc.ID, notif.ResponseCodes); err != nil {
					w.log.Warn("failed to save response codes on CPNotification", "process_id", notifProc.ID, "error", err)
				} else if len(notif.ResponseCodes) > 0 {
					notifProc.ResponseCodes = notif.ResponseCodes
				}
			}
			// ABLEHNUNG_PT = edanet rejected our outbound message (e.g. ResponseCode 55 = unknown Zählpunkt).
			// A rejection can carry more than one ResponseCode (e.g. 181+76 for EC_PODLIST) —
			// format as "response_codes=[...]" so the frontend's parseEdaErrorCodes() shows all of them.
			// Mark the EDA process as rejected so it doesn't stay stuck in "sent".
			if strings.HasPrefix(notif.MessageCode, "ABLEHNUNG") && notifProc != nil {
				errMsg := fmt.Sprintf("%s response_codes=%v", notif.MessageCode, notif.ResponseCodes)
				now := time.Now().UTC()
				if err := w.edaProcRepo.UpdateStatus(ctx, notifProc.ID, "rejected", &now, errMsg); err != nil {
					w.log.Warn("ABLEHNUNG_PT: failed to mark process rejected",
						"process_id", notifProc.ID,
						"error", err,
					)
				} else {
					w.log.Warn("ABLEHNUNG_PT: process rejected by edanet",
						"process_id", notifProc.ID,
						"process_type", notifProc.ProcessType,
						"response_codes", notif.ResponseCodes,
					)
					// Send error notification email to the EEG operator (non-blocking).
					notifProc.Status = "rejected"
					notifProc.ErrorMsg = errMsg
					if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, notifProc.EegID); eegErr == nil {
						go w.sendEDAErrorNotification(context.WithoutCancel(ctx), notifProc, eeg)
					}
				}
			}
			// ANTWORT_CPF (ResponseCode 70) = Netzbetreiber accepted the
			// Teilnahmefaktor-Änderung. Unlike CR_REQ_PT (where the actual data
			// arrives later via DATEN_CRMSG), this CPNotification IS the final
			// answer for EC_PRTFACT_CHG — mark the process completed and apply
			// the confirmed factor, mirroring the other post-confirmation actions
			// (EC_REQ_ONL confirmed → registriert_seit, CM_REV_SP confirmed →
			// abgemeldet_am). Without this the process stayed stuck at "sent"
			// forever and the factor was never written to eeg_meter_participations.
			if strings.HasPrefix(notif.MessageCode, "ANTWORT") && notifProc != nil &&
				notifProc.ProcessType == "EC_PRTFACT_CHG" {
				now := time.Now().UTC()
				if err := w.edaProcRepo.UpdateStatus(ctx, notifProc.ID, "completed", &now, ""); err != nil {
					w.log.Warn("ANTWORT_CPF: failed to mark process completed",
						"process_id", notifProc.ID,
						"error", err,
					)
				} else if notifProc.MeterPointID != nil && notifProc.ParticipationFactor != nil {
					if err := w.participationRepo.UpsertFactor(ctx, notifProc.EegID, *notifProc.MeterPointID, *notifProc.ParticipationFactor, shareTypeOrDefault(notifProc.ShareType), factorValidFrom(notifProc.ValidFrom, time.Now()), ""); err != nil {
						w.log.Warn("ANTWORT_CPF: failed to apply confirmed participation factor",
							"process_id", notifProc.ID,
							"meter_point_id", *notifProc.MeterPointID,
							"error", err,
						)
					} else {
						w.log.Info("ANTWORT_CPF: participation factor confirmed and applied",
							"process_id", notifProc.ID,
							"meter_point_id", *notifProc.MeterPointID,
							"factor", *notifProc.ParticipationFactor,
						)
					}
				} else {
					w.log.Warn("ANTWORT_CPF: process completed but missing meter_point_id/participation_factor, factor not applied",
						"process_id", notifProc.ID,
					)
				}
			}
			if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
				w.log.Warn("failed to mark CPNotification as processed", "id", msgID, "error", err)
			}
		case edaxml.IsEDASendError(msg.XMLPayload):
			w.handleEDASendError(ctx, msgID, msg)
			if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
				w.log.Warn("failed to mark EDASendError as processed", "id", msgID, "error", err)
			}
		case edaxml.IsCMRevoke(msg.XMLPayload):
			eegID, err := w.processCMRevoke(ctx, msgID, msg)
			if err != nil {
				w.log.Error("CMRevoke processing failed",
					"message_id", msg.ID,
					"error", err,
				)
				w.storeError(ctx, nil, msg, err)
			} else {
				if eegID != uuid.Nil {
					if err := w.edaMsgRepo.UpdateEegID(ctx, msgID, eegID); err != nil {
						w.log.Warn("failed to set eeg_id on CMRevoke", "id", msgID, "error", err)
					}
				}
				if err := w.edaMsgRepo.MarkProcessed(ctx, msgID); err != nil {
					w.log.Warn("failed to mark CMRevoke as processed", "id", msgID, "error", err)
				}
			}
		default:
			w.log.Warn("unknown inbound message type, stored in error log",
				"process", msg.Process,
				"message_id", msg.ID,
			)
			w.storeError(ctx, nil, msg, fmt.Errorf("unhandled message type: %q", msg.Process))
			w.notifyUnhandledInbound(ctx, msg)
		}
	}
	return persisted
}

// storeError persists a failed inbound message to eda_errors for operator review.
func (w *Worker) storeError(ctx context.Context, eegID *uuid.UUID, msg *types.Message, cause error) {
	if err := w.recordError(ctx, eegID, msg, cause); err != nil {
		w.log.Warn("failed to persist EDA error record", "error", err)
	}
}

// recordError writes the dead-letter record and reports whether that worked.
func (w *Worker) recordError(ctx context.Context, eegID *uuid.UUID, msg *types.Message, cause error) error {
	e := &domain.EDAError{
		Direction:   types.DirectionInbound,
		MessageType: msg.Process,
		Subject:     msg.Subject,
		RawContent:  msg.XMLPayload,
		ErrorMsg:    cause.Error(),
	}
	if eegID != nil {
		e.EegID = eegID
	}
	return w.edaErrorRepo.Create(ctx, e)
}

// handleEDASendError processes an EDASendError response from the edanet gateway.
// It looks up the original outbound message by subject and marks the corresponding
// EDA process as failed with the gateway's reason text.
func (w *Worker) handleEDASendError(ctx context.Context, dbMsgID uuid.UUID, msg *types.Message) {
	edaErr, err := edaxml.ParseEDASendError(msg.XMLPayload)
	if err != nil {
		w.log.Warn("failed to parse EDASendError", "error", err)
		return
	}

	w.log.Warn("EDASendError received from edanet gateway",
		"mail_subject", edaErr.MailSubject,
		"reason", edaErr.ReasonText,
	)

	// Find the outbound message that triggered this error by matching the email subject.
	row := w.db.QueryRow(ctx,
		`SELECT id, eda_process_id, eeg_id FROM eda_messages
		 WHERE subject = $1 AND direction = 'outbound'
		 ORDER BY created_at DESC
		 LIMIT 1`,
		edaErr.MailSubject,
	)
	var outboundMsgID uuid.UUID
	var processIDPtr, eegIDPtr *uuid.UUID
	if err := row.Scan(&outboundMsgID, &processIDPtr, &eegIDPtr); err != nil {
		w.log.Warn("EDASendError: could not find matching outbound message",
			"subject", edaErr.MailSubject,
			"error", err,
		)
		// Set msg.Subject so the subject is preserved in the dead-letter entry.
		msg.Subject = edaErr.MailSubject
		w.storeError(ctx, nil, msg, fmt.Errorf("EDASendError (no matching process found): %s", edaErr.ReasonText))
		return
	}

	// Mark the outbound message itself as error so it's visible in the Nachrichten tab.
	if outboundMsgID != uuid.Nil {
		if err := w.edaMsgRepo.MarkError(ctx, outboundMsgID, edaErr.ReasonText); err != nil {
			w.log.Warn("EDASendError: failed to mark outbound message as error",
				"msg_id", outboundMsgID,
				"error", err,
			)
		}
	}

	// Mark the EDA process as error.
	if processIDPtr != nil && *processIDPtr != uuid.Nil {
		if err := w.edaProcRepo.UpdateStatus(ctx, *processIDPtr, "error", nil, edaErr.ReasonText); err != nil {
			w.log.Warn("EDASendError: failed to mark process as error",
				"process_id", *processIDPtr,
				"error", err,
			)
		} else {
			w.log.Info("EDASendError: process marked as error",
				"process_id", *processIDPtr,
				"reason", edaErr.ReasonText,
			)
			// Send error notification email to the EEG operator (non-blocking).
			if proc, lookupErr := w.edaProcRepo.GetByID(ctx, *processIDPtr); lookupErr == nil {
				if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, proc.EegID); eegErr == nil {
					go w.sendEDAErrorNotification(context.WithoutCancel(ctx), proc, eeg)
				}
			}
		}
	}

	// Update the eda_message record (the EDASendError itself) with the eeg_id if available.
	if eegIDPtr != nil && *eegIDPtr != uuid.Nil {
		if err := w.edaMsgRepo.UpdateEegID(ctx, dbMsgID, *eegIDPtr); err != nil {
			w.log.Warn("EDASendError: failed to set eeg_id", "error", err)
		}
	}

	// Set msg.Subject so it's preserved in the dead-letter entry (the EDASendError itself
	// doesn't have a meaningful subject — store the referenced outbound subject instead).
	msg.Subject = edaErr.MailSubject

	// Always store in eda_errors so the operator sees it in the Fehler tab.
	w.storeError(ctx, eegIDPtr, msg, fmt.Errorf("EDASendError: %s", edaErr.ReasonText))
}

// meteringPointTagRe matches <MeteringPoint> under any XML namespace prefix
// (cp:, ct:, ns0:, ns1:, or none) — the tag name is consistent across every EDA
// document type (CMRequest, CPRequest, CMRevoke, ConsumptionRecord, ECMPList).
var meteringPointTagRe = regexp.MustCompile(`<[A-Za-z0-9]*:?MeteringPoint[^>]*>([^<]+)</[A-Za-z0-9]*:?MeteringPoint>`)

// extractZaehlpunkte pulls all distinct Zählpunkt/ECID values out of a raw EDA XML
// payload for storage in eda_messages.zaehlpunkt. Most message types carry exactly one;
// ECMPList (Zählpunktliste) responses can carry many, so all distinct values are
// space-joined. Storing this separately lets the messages list be filtered by Zählpunkt
// via an indexed lookup instead of an ILIKE scan over the (often >100KB) xml_payload.
func extractZaehlpunkte(xmlPayload string) string {
	matches := meteringPointTagRe.FindAllStringSubmatch(xmlPayload, -1)
	if len(matches) == 0 {
		return ""
	}
	seen := make(map[string]bool, len(matches))
	var values []string
	for _, m := range matches {
		v := strings.TrimSpace(m[1])
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		values = append(values, v)
		if len(values) >= 500 {
			break
		}
	}
	return strings.Join(values, " ")
}

// storeInboundMessage persists an inbound EDA message and returns its DB id.
func (w *Worker) storeInboundMessage(ctx context.Context, msg *types.Message) (uuid.UUID, error) {
	q := `INSERT INTO eda_messages
	        (message_id, process, message_type, subject, body, direction, status, xml_payload, error_msg, from_address, to_address, zaehlpunkt)
	      VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	      RETURNING id`
	var id uuid.UUID
	err := w.db.QueryRow(ctx, q,
		msg.ID,
		msg.Process,
		msg.Process,
		msg.Subject,
		msg.EmailBody,
		msg.Direction,
		StatusPending,
		msg.XMLPayload,
		"",
		msg.From,
		msg.To,
		extractZaehlpunkte(msg.XMLPayload),
	).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert eda_message: %w", err)
	}
	return id, nil
}

// processCRMsg parses a ConsumptionRecord XML message and stores the energy
// readings in the energy_readings table. Returns the EEG ID if determinable.
func (w *Worker) processCRMsg(ctx context.Context, msgID uuid.UUID, msg *types.Message) (uuid.UUID, error) {
	record, err := edaxml.ParseCRMsg(msg.XMLPayload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse CR_MSG XML: %w", err)
	}

	// Skip simulation documents — do not import into production data.
	if record.DocumentMode == "SIMU" {
		w.log.Info("skipping SIMU CR_MSG document", "zaehlpunkt", record.Zaehlpunkt)
		return uuid.Nil, nil
	}

	if record.Zaehlpunkt == "" {
		return uuid.Nil, fmt.Errorf("CR_MSG has no MeteringPoint (Zählpunkt)")
	}

	// Enforce transition date: skip individual readings that predate it.
	// The DB stores eda_transition_date as a bare date (e.g. 2026-04-07), which pgx
	// loads as midnight UTC. EDA period starts are in Vienna local time (UTC+1/+2).
	// Re-interpret the date as Vienna midnight so that e.g. April 7 00:00 Vienna
	// (= April 6 22:00 UTC) is not incorrectly filtered when transition = April 7.
	//
	// Filtering happens per reading timestamp, not per block: a block's PeriodStart
	// only marks where the block begins, but a block commonly spans several days
	// (e.g. a week), so a block that starts before the transition date can still
	// contain individual intervals on/after it. Dropping the whole block would
	// silently discard those legitimately-post-transition readings too.
	var knownEegID uuid.UUID
	var transitionVienna time.Time
	if record.GemeinschaftID != "" {
		eeg, lookupErr := w.eegRepo.GetByGemeinschaftID(ctx, record.GemeinschaftID)
		if lookupErr == nil {
			knownEegID = eeg.ID
			if eeg.EdaTransitionDate != nil {
				td := *eeg.EdaTransitionDate
				transitionVienna = time.Date(td.Year(), td.Month(), td.Day(), 0, 0, 0, 0, viennaLoc)
			}
		}
	}

	// Look up the currently active meter point for this Zählpunkt — used only for the
	// direction-plausibility check below (a "does the stored config look wrong right now"
	// heads-up), not for attaching readings. Reading attachment is resolved per-timestamp
	// below, since GetByZaehlpunkt only ever returns "whichever row is active now".
	//
	// A Zählpunkt with no currently-active row (deregistered, or a late/backfilled CR_MSG
	// arriving for one that's since been recycled) is NOT an error here — it just means
	// there's nothing to run the plausibility check against. The message must still be
	// processed: the per-timestamp resolve() below finds the historically-correct row via
	// GetByZaehlpunktAtTime regardless of whether anything is active today.
	mp, err := w.meterPointRepo.GetByZaehlpunkt(ctx, record.Zaehlpunkt)
	if err != nil {
		w.log.Info("CR_MSG: no currently active meter point for this Zählpunkt — skipping direction-plausibility check, still resolving readings per timestamp",
			"zaehlpunkt", record.Zaehlpunkt,
		)
		mp = nil
	} else if knownEegID == uuid.Nil {
		knownEegID = mp.EegID
	}

	// Plausibility check: the OBIS codes in the message themselves imply a direction
	// (consumption vs. generation schema) independent of what we have stored for this
	// Zählpunkt. A mismatch is a strong signal that this Zählpunkt was registered with the
	// wrong Energierichtung (e.g. a prosumer's two Zählpunkte swapped during onboarding, or
	// during a manual EDA re-registration) — alert the operator rather than fail silently.
	if mp != nil {
		if detected := detectSchemaDirection(record); detected != "" && detected != mp.Energierichtung {
			w.log.Warn("CR_MSG OBIS schema does not match stored Energierichtung — possible Zählpunkt mix-up",
				"zaehlpunkt", record.Zaehlpunkt,
				"stored_direction", mp.Energierichtung,
				"detected_direction", detected,
			)
			go w.notifyDirectionMismatch(context.WithoutCancel(ctx), mp, detected)
		}
	}

	// Resolve the correct meter_point_id PER READING TIMESTAMP rather than once for the
	// whole message: a Zählpunkt can be recycled across members (Mieterwechsel), and a
	// CR_MSG can carry late/corrected data that predates such a handover. Resolving once
	// via "whichever row is currently active" would silently attach the old member's
	// readings to the new member's row (or vice versa).
	mpCache := map[time.Time]uuid.UUID{}
	mpNotFound := map[time.Time]bool{}
	resolve := func(ts time.Time) (uuid.UUID, bool) {
		if id, ok := mpCache[ts]; ok {
			return id, true
		}
		if mpNotFound[ts] {
			return uuid.Nil, false
		}
		resolved, err := w.meterPointRepo.GetByZaehlpunktAtTime(ctx, knownEegID, record.Zaehlpunkt, ts)
		if err != nil {
			w.log.Warn("CR_MSG: no meter point covers this Zählpunkt at the reading's timestamp — skipping reading",
				"zaehlpunkt", record.Zaehlpunkt,
				"ts", ts,
				"error", err,
			)
			mpNotFound[ts] = true
			return uuid.Nil, false
		}
		mpCache[ts] = resolved.ID
		return resolved.ID, true
	}

	readings := buildReadingsFromCRMsg(resolve, record, transitionVienna)
	if len(readings) == 0 {
		w.log.Info("CR_MSG produced no energy readings", "zaehlpunkt", record.Zaehlpunkt)
	} else {
		n, err := w.readingRepo.BulkUpsert(ctx, readings)
		if err != nil {
			return uuid.Nil, fmt.Errorf("store energy readings: %w", err)
		}
		w.log.Info("CR_MSG imported",
			"zaehlpunkt", record.Zaehlpunkt,
			"readings", n,
		)
	}

	// Mark the corresponding CR_REQ_PT process as completed when a DATEN_CRMSG
	// arrives for its Zählpunkt — but only if this message's own period actually
	// overlaps the requested range. Edanet does not echo our ConversationID in the
	// response, so we match by Zählpunkt scoped to the resolved EEG (Mehrfachteilnahme
	// can have open CR_REQ_PT processes for the same Zählpunkt in two EEGs); without
	// the overlap check, a routine daily push for unrelated recent dates that happens
	// to arrive before the real historical answer would wrongly close out the request,
	// leaving the actually-requested data silently undelivered.
	//
	// A Zählpunkt can have several CR_REQ_PT requests in flight simultaneously (e.g. a
	// large historical range split into weekly chunks sent back-to-back) — check every
	// candidate's own period instead of only the most recently initiated one, otherwise
	// a response for an earlier chunk never gets matched to anything.
	if candidates, err := w.edaProcRepo.ListSentReqPTByZaehlpunkt(ctx, knownEegID, record.Zaehlpunkt); err == nil {
		var matched *domain.EDAProcess
		for i := range candidates {
			c := &candidates[i]
			if c.ValidFrom == nil || c.DateTo == nil || crMsgOverlapsRange(record, *c.ValidFrom, *c.DateTo) {
				matched = c
				break
			}
		}
		if matched != nil {
			now := time.Now().UTC()
			if upErr := w.edaProcRepo.UpdateStatus(ctx, matched.ID, "completed", &now, ""); upErr != nil {
				w.log.Warn("CR_MSG: failed to mark CR_REQ_PT process completed",
					"zaehlpunkt", record.Zaehlpunkt,
					"error", upErr,
				)
			} else {
				w.log.Info("CR_MSG: CR_REQ_PT process marked completed",
					"zaehlpunkt", record.Zaehlpunkt,
					"process_id", matched.ID,
				)
			}
			// Tag the message so it shows up under this process in the EDA-Prozesse UI —
			// only for the overlapping message, same reasoning as the completion check above.
			if upErr := w.edaMsgRepo.UpdateProcessID(ctx, msgID, matched.ID); upErr != nil {
				w.log.Warn("CR_MSG: failed to set eda_process_id", "id", msgID, "process_id", matched.ID, "error", upErr)
			}
		} else if len(candidates) > 0 {
			w.log.Info("CR_MSG: message period does not overlap any open CR_REQ_PT request — leaving them in 'sent' status",
				"zaehlpunkt", record.Zaehlpunkt,
				"candidate_count", len(candidates),
			)
		}
	}

	return knownEegID, nil
}

// buildReadingsFromCRMsg maps CR_MSG OBIS blocks to domain.EnergyReading values.
//
// Field convention (matches XLSX import and report SQL):
//
//	CONSUMPTION meter  →  wh_self      = EEG share consumed ("Bezug EEG" / "Ausgetauscht")
//	                       wh_community = allocated EEG energy (G.02, informational)
//	                       wh_total     = Gesamtbezug
//
//	GENERATION meter   →  wh_community = EEG share fed in ("Einspeisung EEG")
//	                       wh_self      = Resteinspeisung ins öffentliche Netz
//	                       wh_total     = Gesamterzeugung
//
// OBIS mapping per schema 01.41 (ebutilities.at, December 2023):
//
//	Consumption meter (Bezugs-ZP, 1.9.0):
//	  G.01         → wh_total     Gesamtbezug — G.01T is ignored entirely: some
//	                               Netzbetreiber report it as a persistent 0 while
//	                               the real total is only in plain G.01 (observed
//	                               2026-09-04, AT0082300807...19832).
//	  G.02         → wh_community  Zuteilung (kann > Bezug sein — informational only)
//	  G.03 / G.03R → wh_self      Eigendeckung = tatsächlich bezogener EEG-Anteil
//
//	Generation meter (Einspeise-ZP, 2.9.0):
//	  G.01         → wh_total     Gesamterzeugung — always the plain (unscaled) total,
//	                               same as consumption. G.01T is NOT used for wh_total.
//	  G.01T        → (scratch)    Teilnahmefaktor-scaled total, used only as the basis
//	                               for wh_community below; falls back to G.01 if no
//	                               G.01T is present in the message.
//	  P.01T        → residual     Restnetzüberschuss (Resteinspeisung ins öffentliche Netz)
//	                 → wh_community = (G.01T, or G.01 if absent) − P.01T  (Einspeisung in EEG)
//	                 → wh_self     = P.01T              (Resteinspeisung)
//
//	Old schema (≤01.30):
//	  Consumption 1.9.0 P.01 → wh_self      (EEG share, same convention as G.03)
//	  Generation  2.9.0 P.01 → wh_community (EEG share, same convention as new schema)
//
// Values are in kWh (UOM=KWH as per ConsumptionRecord schema).
// worseQuality returns true if a is a LOWER-quality reading than b, ignoring
// empty codes (no quality info must not drag a slot down). A reading slot is
// assembled from several OBIS components (G.01, G.03, P.01T, …); if any billing-
// relevant component is marked faulty, the whole slot must carry that mark —
// otherwise an L3 Eigendeckung next to an L1 total would be billed as L1.
// Order (worst first): L3 < L0 < L2 < L1; unknown non-empty codes rank like L0.
func worseQuality(a, b string) bool {
	if a == "" {
		return false
	}
	if b == "" {
		return true
	}
	rank := func(q string) int {
		switch q {
		case "L3":
			return 0
		case "L2":
			return 2
		case "L1":
			return 3
		default: // L0 and unknown codes
			return 1
		}
	}
	return rank(a) < rank(b)
}

// crMsgOverlapsRange reports whether any Energy block in the record covers at least
// part of [from, to) (to is exclusive, matching the CR_REQ_PT request convention).
func crMsgOverlapsRange(record *edaxml.CRMsgRecord, from, to time.Time) bool {
	for _, block := range record.Energies {
		if block.PeriodStart.Before(to) && block.PeriodEnd.After(from) {
			return true
		}
	}
	return false
}

// detectSchemaDirection inspects the OBIS MeterCodes in a parsed CR_MSG record and returns
// which Energierichtung they imply — independent of what any particular Zählpunkt is stored
// as in our own database. G.02/G.03/G.03R are inherently consumption-meter codes (per the
// mapping in buildReadingsFromCRMsg); P.01T (or old-schema 2.9.0 P.01) is generation-only.
// Returns "" when the record carries no direction signal (e.g. only G.01/G.01T totals) or a
// contradictory one (both signals present) — callers should treat "" as "no opinion".
func detectSchemaDirection(record *edaxml.CRMsgRecord) string {
	sawConsumption := false
	sawGeneration := false
	for _, block := range record.Energies {
		for _, ed := range block.Data {
			mc := ed.MeterCode
			switch {
			case strings.Contains(mc, "G.02"), strings.Contains(mc, "G.03"):
				sawConsumption = true
			case strings.Contains(mc, "P.01T"):
				sawGeneration = true
			case strings.Contains(mc, "P.01") && strings.Contains(mc, "2.9.0"):
				sawGeneration = true
			}
		}
	}
	switch {
	case sawConsumption && !sawGeneration:
		return "CONSUMPTION"
	case sawGeneration && !sawConsumption:
		return "GENERATION"
	default:
		return ""
	}
}

// transitionAt: zero value means no transition-date filtering; otherwise positions
// with ts before transitionAt are skipped (see the transition-date comment in processCRMsg).
func buildReadingsFromCRMsg(resolve func(ts time.Time) (uuid.UUID, bool), record *edaxml.CRMsgRecord, transitionAt time.Time) []domain.EnergyReading {
	type accReading struct {
		domain.EnergyReading
		residual       float64 // P.01T scratch: Restnetzüberschuss (generation 01.41 only)
		hasResidual    bool
		hasOldGenComm  bool    // true when old-schema 2.9.0 P.01 set wh_community (generation meter)
		scaledTotal    float64 // generation G.01T scratch: basis for wh_community, NOT wh_total
		hasScaledTotal bool
	}

	byTS := map[time.Time]*accReading{}
	skippedTS := map[time.Time]bool{}
	if !transitionAt.IsZero() {
		for _, block := range record.Energies {
			for _, ed := range block.Data {
				for _, pos := range ed.Positions {
					if pos.From.Before(transitionAt) {
						skippedTS[pos.From] = true
					}
				}
			}
		}
	}

	for _, block := range record.Energies {
		for _, ed := range block.Data {
			mc := ed.MeterCode
			isGenerationDir := strings.Contains(mc, "2.9.0")

			// Skip unrecognized OBIS codes (neither 1.9.0 nor 2.9.0).
			if !strings.Contains(mc, "1.9.0") && !isGenerationDir {
				continue
			}

			// P.01T (with T suffix): Restnetzüberschuss — generation 01.41 only.
			isResidualExport := strings.Contains(mc, "P.01T")
			// P.01 (no T): old schema EEG community share code.
			isOldCommunity := strings.Contains(mc, "P.01") && !strings.Contains(mc, "P.01T")
			// G.03 / G.03R: Eigendeckung — tatsächlich bezogener EEG-Anteil (consumption only).
			// Note: G.03/G.03R always carry the 2.9.0 OBIS prefix even on consumption meters —
			// do NOT gate on isConsumptionDir here.
			isSelfCoverage := strings.Contains(mc, "G.03")
			// G.02: allocated EEG energy (consumption only, can exceed actual consumption).
			// Same note: 2.9.0 prefix on consumption meter — do NOT gate on isConsumptionDir.
			isAllocation := strings.Contains(mc, "G.02")
			// G.01T: total × Teilnahmefaktor (Mehrfachteilnahme-scaled). Never sets
			// wh_total — that is always plain G.01 (some Netzbetreiber report G.01T
			// as a persistent 0 on the consumption side while G.01 has the real
			// total, observed 2026-09-04, AT0082300807...19832).
			// On generation meters G.01T is still captured as a scratch value: it's
			// the basis for wh_community = G.01T − P.01T further down, since both
			// must be on the same (community-scaled) basis — using the unscaled
			// G.01 there would overstate wh_community for meters with
			// Mehrfachteilnahme/participation <100%. Falls back to G.01 if no
			// G.01T is present at all.
			isScaledTotal := strings.Contains(mc, "G.01T")

			for _, pos := range ed.Positions {
				ts := pos.From
				if skippedTS[ts] {
					continue
				}
				if _, ok := byTS[ts]; !ok {
					meterPointID, ok := resolve(ts)
					if !ok {
						skippedTS[ts] = true
						continue
					}
					byTS[ts] = &accReading{
						EnergyReading: domain.EnergyReading{
							MeterPointID: meterPointID,
							Ts:           ts,
							Source:       "eda",
							Quality:      pos.Quality,
						},
					}
				}
				r := byTS[ts]
				// Keep the WORST non-empty quality seen across all OBIS codes for this
				// slot: if any component (e.g. the billed G.03 Eigendeckung) is faulty,
				// the slot must not be billed just because another component is L1.
				if worseQuality(pos.Quality, r.Quality) {
					r.Quality = pos.Quality
				}

				switch {
				case isResidualExport:
					// Generation 01.41: P.01T = Restnetzüberschuss.
					// wh_community = wh_total − P.01T, computed after all codes are processed.
					r.residual = pos.Value
					r.hasResidual = true

				case isAllocation:
					// G.02: EEG allocation (informational, can exceed G.03) → wh_community.
					// Inherently a consumption-meter code; 2.9.0 OBIS prefix is expected here.
					r.WhCommunity = pos.Value

				case isSelfCoverage:
					// G.03 / G.03R: Eigendeckung = tatsächlicher EEG-Anteil → wh_self.
					// Inherently a consumption-meter code; 2.9.0 OBIS prefix is expected here.
					r.WhSelf = pos.Value

				case isOldCommunity && isGenerationDir:
					// Old schema 2.9.0 P.01: EEG share fed in → wh_community.
					r.WhCommunity = pos.Value
					r.hasOldGenComm = true

				case isOldCommunity:
					// Old schema 1.9.0 P.01: EEG share consumed → wh_self.
					r.WhSelf = pos.Value

				case isScaledTotal && isGenerationDir:
					// Generation G.01T: scratch only — see comment above. Does NOT
					// set wh_total.
					r.scaledTotal = pos.Value
					r.hasScaledTotal = true

				case isScaledTotal:
					// Consumption G.01T: ignored — see comment above.

				default:
					// G.01 (either direction), or codes without suffix: total → wh_total.
					r.WhTotal = pos.Value
				}
			}
		}
	}

	result := make([]domain.EnergyReading, 0, len(byTS))
	for _, acc := range byTS {
		r := &acc.EnergyReading
		if acc.hasResidual {
			// Generation 01.41: derive Einspeisung in EEG and Resteinspeisung.
			// Basis is the Teilnahmefaktor-scaled G.01T when present (same scaled
			// basis as P.01T), falling back to the plain G.01 total otherwise.
			basis := r.WhTotal
			if acc.hasScaledTotal {
				basis = acc.scaledTotal
			}
			if basis > acc.residual {
				r.WhCommunity = basis - acc.residual
			}
			r.WhSelf = acc.residual
		} else if acc.hasOldGenComm && r.WhTotal > 0 && r.WhCommunity > 0 && r.WhTotal > r.WhCommunity {
			// Old schema generation: P.01 → wh_community already set; derive Resteinspeisung.
			r.WhSelf = r.WhTotal - r.WhCommunity
		}
		// Consumption: wh_self (G.03) and wh_community (G.02) already set in the loop above.
		result = append(result, *r)
	}
	return result
}

// processCPDocument handles an incoming CPDocument confirmation from the Netzbetreiber,
// matching it to the open EDA process via ConversationID and updating its status.
// Returns the EEG ID of the matched process so the caller can tag the stored message.
func (w *Worker) processCPDocument(ctx context.Context, msgID uuid.UUID, msg *types.Message) (uuid.UUID, error) {
	result, err := edaxml.ParseCPDocument(msg.XMLPayload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse CPDocument: %w", err)
	}

	if result.ConversationID == "" {
		w.log.Warn("CPDocument has no ConversationID — cannot match process",
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	proc, err := w.edaProcRepo.GetByConversationID(ctx, result.ConversationID)
	if err != nil {
		// No matching process — log and ignore (might be from a previous deployment).
		w.log.Warn("CPDocument: no matching EDA process",
			"conversation_id", result.ConversationID,
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, proc.ID); err != nil {
		w.log.Warn("CPDocument: failed to set eda_process_id", "id", msgID, "process_id", proc.ID, "error", err)
	}

	// Map EDA MessageCode to internal process status.
	var newStatus string
	var errMsg string
	switch result.MessageCode {
	case "ERSTE_ANM":
		newStatus = "first_confirmed"
	case "FINALE_ANM", "ABSCHLUSS_ECON":
		newStatus = "confirmed"
	default:
		if strings.HasPrefix(result.MessageCode, "ABGELEHNT") ||
			strings.HasPrefix(result.MessageCode, "ABLEHNUNG") {
			newStatus = "rejected"
			errMsg = result.MessageCode
		} else {
			// Unknown code — don't change status, but tell the operator instead of only logging.
			w.log.Info("CPDocument: unhandled MessageCode",
				"message_code", result.MessageCode,
				"conversation_id", result.ConversationID,
			)
			w.notifyUnknownProcessAnswer(ctx, proc, "CPDocument", result.MessageCode, nil)
			return proc.EegID, nil
		}
	}

	now := time.Now().UTC()
	var completedAt *time.Time
	if newStatus == "confirmed" || newStatus == "rejected" {
		completedAt = &now
	}

	if err := w.edaProcRepo.UpdateStatus(ctx, proc.ID, newStatus, completedAt, errMsg); err != nil {
		return uuid.Nil, fmt.Errorf("update EDA process status: %w", err)
	}

	w.log.Info("CPDocument: EDA process updated",
		"process_id", proc.ID,
		"conversation_id", result.ConversationID,
		"message_code", result.MessageCode,
		"new_status", newStatus,
	)

	// Send error notification email to the EEG operator when process is rejected (non-blocking).
	if newStatus == "rejected" {
		proc.Status = newStatus
		proc.ErrorMsg = errMsg
		if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, proc.EegID); eegErr == nil {
			go w.sendEDAErrorNotification(context.WithoutCancel(ctx), proc, eeg)
		}
	}

	return proc.EegID, nil
}

// processCMNotification handles an incoming CMNotification from the Netzbetreiber.
// These arrive during the EC_REQ_ONL flow:
//
//	ANTWORT_ECON     — intermediate acknowledgement (no status change)
//	ZUSTIMMUNG_ECON  — consent granted → first_confirmed
//	ABLEHNUNG_ECON   — consent denied  → rejected
//
// Returns the EEG ID of the matched process so the caller can tag the stored message.
func (w *Worker) processCMNotification(ctx context.Context, msgID uuid.UUID, msg *types.Message) (uuid.UUID, error) {
	result, err := edaxml.ParseCMNotification(msg.XMLPayload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse CMNotification: %w", err)
	}

	// Store the concrete inbound CMNotification code in eda_messages so the UI
	// can distinguish ANTWORT_ECON, ZUSTIMMUNG_ECON and ABLEHNUNG_ECON.
	if result.MessageCode != "" {
		if err := w.edaMsgRepo.UpdateClassification(ctx, msgID, result.MessageCode); err != nil {
			w.log.Warn("CMNotification: failed to update message classification",
				"id", msgID,
				"message_code", result.MessageCode,
				"error", err,
			)
		}
	}

	if result.ConversationID == "" {
		w.log.Warn("CMNotification has no ConversationID — cannot match process",
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	// The XML ConversationId strips hyphens (e.g. "4c3240df6a5742b9...").
	// Re-add hyphens so it matches the UUID stored in the DB.
	convID := result.ConversationID
	if len(convID) == 32 {
		convID = convID[:8] + "-" + convID[8:12] + "-" + convID[12:16] + "-" + convID[16:20] + "-" + convID[20:]
	}

	proc, err := w.edaProcRepo.GetByConversationID(ctx, convID)
	if err != nil {
		w.log.Warn("CMNotification: no matching EDA process",
			"conversation_id", convID,
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, proc.ID); err != nil {
		w.log.Warn("CMNotification: failed to set eda_process_id", "id", msgID, "process_id", proc.ID, "error", err)
	}

	// Persist response codes, meter owner name and portal URL for all CMNotification types.
	meterOwnerName := result.CustomerName1
	if result.CustomerName2 != "" {
		meterOwnerName = result.CustomerName2 + " " + result.CustomerName1
	}
	if err := w.edaProcRepo.UpdateResponseInfo(ctx, proc.ID, result.ResponseCodes, meterOwnerName, result.PortalApprovalURL); err != nil {
		w.log.Warn("CMNotification: failed to save response info", "process_id", proc.ID, "error", err)
	}

	var newStatus string
	var errMsg string
	switch result.MessageCode {
	case "ANTWORT_ECON":
		// Intermediate step — NB acknowledged the request, no status change yet.
		w.log.Info("CMNotification: ANTWORT_ECON received (intermediate ack)",
			"conversation_id", result.ConversationID,
			"metering_point", result.MeteringPoint,
			"response_codes", result.ResponseCodes,
		)
		// Code 182 = kein fernauslbarer Zähler. Per §16e ElWOG muss der NB innerhalb
		// von 2 Monaten einen Smart Meter einbauen. Mitglied per E-Mail informieren.
		for _, code := range result.ResponseCodes {
			if code == "182" {
				w.log.Info("CMNotification: ANTWORT_ECON code 182 — kein Smartmeter, sende Kundenbenachrichtigung",
					"process_id", proc.ID, "zaehlpunkt", proc.Zaehlpunkt)
				if proc.CustomerNotifiedAt == nil && proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
					go w.sendSmartmeterInfoEmail(context.WithoutCancel(ctx), proc, result.PortalApprovalURL)
				}
				break
			}
		}
		return proc.EegID, nil
	case "ZUSTIMMUNG_ECON":
		newStatus = "first_confirmed"
		// Store the NB-assigned ConsentId on the meter point so it can be used for CM_REV_SP.
		if result.ConsentID != "" && proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
			if err := w.meterPointRepo.UpdateConsentID(ctx, *proc.MeterPointID, result.ConsentID); err != nil {
				w.log.Warn("failed to store consent_id after ZUSTIMMUNG_ECON",
					"meter_point_id", *proc.MeterPointID, "error", err)
			}
		}
		// Advance onboarding status so the 72h "Datenfreigabe ausstehend" reminder no longer fires.
		// ZUSTIMMUNG_ECON means consent was granted; ABSCHLUSS_ECON only arrives close to valid_from.
		if proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
			if err := w.onboardingRepo.SetActiveByMeterPoint(ctx, *proc.MeterPointID); err != nil {
				w.log.Warn("failed to advance onboarding status after ZUSTIMMUNG_ECON",
					"meter_point_id", *proc.MeterPointID, "error", err)
			}
		}
	case "ABLEHNUNG_ECON":
		newStatus = "rejected"
		errMsg = fmt.Sprintf("ABLEHNUNG_ECON response_codes=%v", result.ResponseCodes)
		// Advance onboarding status so the 72h "Datenfreigabe ausstehend" reminder no longer
		// fires — the NB rejected the registration, the member was never waiting to confirm.
		if proc.ProcessType == "EC_REQ_ONL" && proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
			if err := w.onboardingRepo.SetEDARejectedByMeterPoint(ctx, *proc.MeterPointID); err != nil {
				w.log.Warn("failed to advance onboarding status after ABLEHNUNG_ECON",
					"meter_point_id", *proc.MeterPointID, "error", err)
			}
		}
	case "AUFHEBUNG_CCMS_OK":
		// CM_REV_SP confirmed — consent revocation acknowledged by NB.
		newStatus = "completed"
	case "ANTWORT_CCMS":
		// The Netzbetreiber's answer to our CM_REV_SP (AUFHEBUNG_CCMS). Code 176
		// "Zustimmung erfolgreich entzogen" is the final success answer (first seen
		// 2026-11-03, evn netz); AUFHEBUNG_CCMS_OK above has never been observed.
		if proc.ProcessType != "CM_REV_SP" {
			w.log.Info("CMNotification: ANTWORT_CCMS for non-revoke process, ignored",
				"process_type", proc.ProcessType, "conversation_id", result.ConversationID)
			return proc.EegID, nil
		}
		if !revokeAnswerSucceeded(result.ResponseCodes) {
			w.log.Warn("CMNotification: ANTWORT_CCMS without success code — process left unchanged",
				"conversation_id", result.ConversationID, "response_codes", result.ResponseCodes)
			w.notifyUnknownProcessAnswer(ctx, proc, "CMNotification", result.MessageCode, result.ResponseCodes)
			return proc.EegID, nil
		}
		newStatus = "completed"
	case "AUFHEBUNG_CCMS_ABGEL":
		// CM_REV_SP rejected by NB.
		newStatus = "rejected"
		errMsg = fmt.Sprintf("AUFHEBUNG_CCMS_ABGEL response_codes=%v", result.ResponseCodes)
	case "ABBRUCH_ECON":
		newStatus, errMsg = w.abortProcess(ctx, proc, result.MessageCode, result.ResponseCodes)
	default:
		if strings.HasPrefix(result.MessageCode, "ABBRUCH") {
			newStatus, errMsg = w.abortProcess(ctx, proc, result.MessageCode, result.ResponseCodes)
			break
		}
		if strings.HasPrefix(result.MessageCode, "ANTWORT") {
			// Other intermediate acknowledgements (like ANTWORT_ECON above): no status change,
			// nothing the operator has to act on.
			w.log.Info("CMNotification: intermediate ack",
				"message_code", result.MessageCode,
				"conversation_id", result.ConversationID,
				"response_codes", result.ResponseCodes,
			)
			return proc.EegID, nil
		}
		w.log.Info("CMNotification: unhandled MessageCode",
			"message_code", result.MessageCode,
			"conversation_id", result.ConversationID,
		)
		w.notifyUnknownProcessAnswer(ctx, proc, "CMNotification", result.MessageCode, result.ResponseCodes)
		return proc.EegID, nil
	}

	now := time.Now().UTC()
	var completedAt *time.Time
	if newStatus == "rejected" || newStatus == "completed" {
		completedAt = &now
	}

	applied, err := w.edaProcRepo.UpdateStatusForward(ctx, proc.ID, newStatus, completedAt, errMsg)
	if err != nil {
		return uuid.Nil, fmt.Errorf("update EDA process status: %w", err)
	}
	if !applied {
		// Der Prozess steht bereits auf einem hoeheren Status — typischerweise, weil
		// ABSCHLUSS_ECON und ZUSTIMMUNG_ECON im selben Poll-Zyklus eintrafen und der
		// Abschluss zuerst verarbeitet wurde. Die Nachricht ist damit erledigt.
		w.log.Info("CMNotification: Statuswechsel verworfen (Prozess bereits weiter)",
			"process_id", proc.ID,
			"conversation_id", result.ConversationID,
			"message_code", result.MessageCode,
			"aktueller_status", proc.Status,
			"verworfener_status", newStatus,
		)
		return proc.EegID, nil
	}

	w.log.Info("CMNotification: EDA process updated",
		"process_id", proc.ID,
		"conversation_id", result.ConversationID,
		"message_code", result.MessageCode,
		"response_codes", result.ResponseCodes,
		"new_status", newStatus,
	)

	// Post-confirmation actions for CM_REV_SP (AUFHEBUNG_CCMS_OK / ANTWORT_CCMS code 176).
	if newStatus == "completed" && proc.ProcessType == "CM_REV_SP" &&
		proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil &&
		proc.ValidFrom != nil {
		if err := w.meterPointRepo.UpdateAbgemeldetAm(ctx, *proc.MeterPointID, proc.EegID, proc.Zaehlpunkt, *proc.ValidFrom, "Widerruf bestätigt (CM_REV_SP)", "eda"); err != nil {
			w.log.Warn("failed to update abgemeldet_am after CM_REV_SP confirmation",
				"meter_point_id", *proc.MeterPointID, "error", err)
		}
	}

	// Send error notification email to the EEG operator when process is rejected (non-blocking).
	if newStatus == "rejected" {
		proc.Status = newStatus
		proc.ErrorMsg = errMsg
		if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, proc.EegID); eegErr == nil {
			go w.sendEDAErrorNotification(context.WithoutCancel(ctx), proc, eeg)
			// Code 188 (Teilnahmefaktor würde 100 % überschreiten) bzw. 184 (Smart-Meter-Opt-out):
			// Mitglied bekommt eine Anleitung und einen Link zur erneuten Anmeldung.
			if proc.ProcessType == "EC_REQ_ONL" && (hasResponseCode(result.ResponseCodes, "188") || hasResponseCode(result.ResponseCodes, "184")) {
				go w.sendParticipationExceededMail(context.WithoutCancel(ctx), proc, eeg)
			}
		}
	}

	return proc.EegID, nil
}

// revokeAnswerSucceeded reports whether the response codes of an ANTWORT_CCMS
// contain 176 ("Zustimmung erfolgreich entzogen").
func revokeAnswerSucceeded(codes []string) bool {
	for _, c := range codes {
		if strings.TrimSpace(c) == "176" {
			return true
		}
	}
	return false
}

// abortProcess handles ABBRUCH_ECON (and other ABBRUCH_* codes): the Netzbetreiber aborted a
// running process, e.g. with code 203 "Zustimmung wurde entzogen" after the consent was
// granted. Before, the message fell into the default branch — only the codes were stored, the
// process stayed 'first_confirmed' and nobody was told. It is a final state like a rejection:
// status 'rejected' (which also sends the operator mail), and for a registration the onboarding
// request leaves the "Datenfreigabe ausstehend" reminder, as with ABLEHNUNG_ECON.
func (w *Worker) abortProcess(ctx context.Context, proc *domain.EDAProcess, messageCode string, responseCodes []string) (string, string) {
	if proc.ProcessType == "EC_REQ_ONL" && proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
		if err := w.onboardingRepo.SetEDARejectedByMeterPoint(ctx, *proc.MeterPointID); err != nil {
			w.log.Warn("failed to advance onboarding status after ABBRUCH",
				"meter_point_id", *proc.MeterPointID, "error", err)
		}
	}
	return "rejected", fmt.Sprintf("%s response_codes=%v", messageCode, responseCodes)
}

// processECMPList handles an incoming ECMPList message from the Netzbetreiber.
// These arrive at the end of the EC_REQ_ONL flow:
//
//	SENDEN_ECP    — periodic full list of current EC meter points (informational)
//	ABSCHLUSS_ECON — final confirmation of a registration/deregistration → confirmed
//
// Returns the EEG ID of the matched process so the caller can tag the stored message.
func (w *Worker) processECMPList(ctx context.Context, msgID uuid.UUID, msg *types.Message) (uuid.UUID, error) {
	result, err := edaxml.ParseECMPList(msg.XMLPayload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse ECMPList: %w", err)
	}

	// Store the concrete MessageCode (SENDEN_ECP / ABSCHLUSS_ECON) so the UI
	// can show a human-readable label instead of the generic "ECMPList".
	if result.MessageCode != "" {
		if err := w.edaMsgRepo.UpdateClassification(ctx, msgID, result.MessageCode); err != nil {
			w.log.Warn("ECMPList: failed to update message classification",
				"id", msgID,
				"message_code", result.MessageCode,
				"error", err,
			)
		}
	}

	w.log.Info("ECMPList received",
		"message_code", result.MessageCode,
		"ecid", result.ECID,
		"entries", len(result.Entries),
		"conversation_id", result.ConversationID,
	)

	// SENDEN_ECP is the response to our EC_PODLIST request (ANFORDERUNG_ECP).
	// It can also arrive as an unsolicited periodic push — in both cases we try
	// to match an open EC_PODLIST process by ConversationID.
	if result.MessageCode == "SENDEN_ECP" {
		// Backfill consent_ids for meter points that don't have one yet.
		// SENDEN_ECP entries contain the NB-assigned ConsentId for every active meter point.
		consentMap := make(map[string]string, len(result.Entries))
		for _, e := range result.Entries {
			if e.ConsentID != "" {
				consentMap[e.MeteringPoint] = e.ConsentID
			}
		}
		if len(consentMap) > 0 {
			n, backfillErr := w.meterPointRepo.BackfillConsentIDs(ctx, consentMap)
			if backfillErr != nil {
				w.log.Warn("SENDEN_ECP: consent_id backfill failed", "error", backfillErr)
			} else if n > 0 {
				w.log.Info("SENDEN_ECP: backfilled consent_ids", "updated", n)
			}
		}

		// Re-add hyphens if the ConversationID arrived without them (32 hex chars).
		convID := result.ConversationID
		if len(convID) == 32 {
			convID = convID[0:8] + "-" + convID[8:12] + "-" + convID[12:16] + "-" + convID[16:20] + "-" + convID[20:]
		}
		if convID != "" {
			proc, lookupErr := w.edaProcRepo.GetByConversationID(ctx, convID)
			if lookupErr == nil && proc.ProcessType == "EC_PODLIST" {
				if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, proc.ID); err != nil {
					w.log.Warn("SENDEN_ECP: failed to set eda_process_id", "id", msgID, "process_id", proc.ID, "error", err)
				}
				newStatus := "completed"
				if err := w.edaProcRepo.UpdateStatus(ctx, proc.ID, newStatus, nil, ""); err != nil {
					w.log.Warn("failed to complete EC_PODLIST process",
						"process_id", proc.ID, "error", err,
					)
				} else {
					w.log.Info("EC_PODLIST completed via SENDEN_ECP",
						"process_id", proc.ID,
						"entries", len(result.Entries),
					)
				}
				return proc.EegID, nil
			}
		}
		// Unsolicited SENDEN_ECP — tag message by ECID if possible.
		if result.ECID != "" {
			eeg, lookupErr := w.eegRepo.GetByGemeinschaftID(ctx, result.ECID)
			if lookupErr == nil {
				return eeg.ID, nil
			}
		}
		return uuid.Nil, nil
	}

	// ABSCHLUSS_ECON — final confirmation: match open process via ConversationID.
	if result.ConversationID == "" {
		w.log.Warn("ECMPList ABSCHLUSS_ECON has no ConversationID — cannot match process",
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	// Re-add hyphens if the ConversationID arrived without them (32 hex chars).
	// Outbound CMRequest/ECMPList strip hyphens from the UUID; the Netzbetreiber
	// echoes the same format back in ABSCHLUSS_ECON, so we normalise before lookup.
	abschlussConvID := result.ConversationID
	if len(abschlussConvID) == 32 {
		abschlussConvID = abschlussConvID[:8] + "-" + abschlussConvID[8:12] + "-" + abschlussConvID[12:16] + "-" + abschlussConvID[16:20] + "-" + abschlussConvID[20:]
	}

	proc, err := w.edaProcRepo.GetByConversationID(ctx, abschlussConvID)
	if err != nil {
		w.log.Warn("ECMPList: no matching EDA process",
			"conversation_id", abschlussConvID,
			"message_code", result.MessageCode,
		)
		return uuid.Nil, nil
	}

	if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, proc.ID); err != nil {
		w.log.Warn("ECMPList: failed to set eda_process_id", "id", msgID, "process_id", proc.ID, "error", err)
	}

	now := time.Now().UTC()
	if err := w.edaProcRepo.UpdateStatus(ctx, proc.ID, "confirmed", &now, ""); err != nil {
		return uuid.Nil, fmt.Errorf("update EDA process status: %w", err)
	}

	// Post-confirmation actions for EC_REQ_ONL
	if proc.ProcessType == "EC_REQ_ONL" {
		var mpID uuid.UUID
		if proc.MeterPointID != nil {
			mpID = *proc.MeterPointID
		}

		// The meter point this process was originally created for may have been
		// deleted (and possibly recreated) while the confirmation was still in
		// flight — ON DELETE SET NULL orphans meter_point_id in that case. Without
		// this fallback the confirmation below would silently no-op: the NB thinks
		// the Zählpunkt is registered, but nothing in the app reflects it.
		if mpID == uuid.Nil {
			if mp, lookupErr := w.meterPointRepo.GetLatestByZaehlpunktInEEG(ctx, proc.EegID, proc.Zaehlpunkt); lookupErr == nil {
				mpID = mp.ID
				if relinkErr := w.edaProcRepo.SetMeterPointID(ctx, proc.ID, mpID); relinkErr != nil {
					w.log.Warn("failed to re-link orphaned EC_REQ_ONL process to meter point",
						"process_id", proc.ID, "meter_point_id", mpID, "error", relinkErr)
				} else {
					w.log.Info("re-linked orphaned EC_REQ_ONL process to meter point after ABSCHLUSS_ECON",
						"process_id", proc.ID, "meter_point_id", mpID, "zaehlpunkt", proc.Zaehlpunkt)
				}
			} else {
				w.log.Warn("ABSCHLUSS_ECON confirmed but process has no meter_point_id and none found for zaehlpunkt",
					"process_id", proc.ID, "zaehlpunkt", proc.Zaehlpunkt, "error", lookupErr)
			}
		}

		if mpID != uuid.Nil {
			// Update registriert_seit and consent_id from the ECMPList ABSCHLUSS_ECON entry.
			var confirmedDate time.Time
			for _, entry := range result.Entries {
				if entry.MeteringPoint == proc.Zaehlpunkt && !entry.DateFrom.IsZero() {
					confirmedDate = entry.DateFrom
					if err := w.meterPointRepo.UpdateRegistriertSeit(ctx, mpID, proc.EegID, proc.Zaehlpunkt, entry.DateFrom, entry.ConsentID); err != nil {
						w.log.Warn("failed to update registriert_seit after EDA confirmation",
							"meter_point_id", mpID, "error", err)
					}
					// Also store consent_id if present (backup for ZUSTIMMUNG_ECON path).
					if entry.ConsentID != "" {
						if err := w.meterPointRepo.UpdateConsentID(ctx, mpID, entry.ConsentID); err != nil {
							w.log.Warn("failed to store consent_id from ECMPList",
								"meter_point_id", mpID, "error", err)
						}
					}
					break
				}
			}

			// Auto-activate onboarding request.
			if err := w.onboardingRepo.SetActiveByMeterPoint(ctx, mpID); err != nil {
				w.log.Warn("failed to auto-activate onboarding after EDA confirmation",
					"meter_point_id", mpID, "error", err)
			}

			// Transition member REGISTERED → ACTIVE.
			if err := w.memberRepo.ActivateByMeterPoint(ctx, mpID); err != nil {
				w.log.Warn("failed to activate member after EDA confirmation",
					"meter_point_id", mpID, "error", err)
			}

			// Send confirmation email to member.
			go w.sendAnmeldungConfirmationEmail(context.WithoutCancel(ctx), mpID, proc.EegID, proc.Zaehlpunkt, confirmedDate)
		}
	}

	w.log.Info("ECMPList: EDA process confirmed",
		"process_id", proc.ID,
		"conversation_id", result.ConversationID,
		"entries", len(result.Entries),
	)
	return proc.EegID, nil
}

// maxJobRetries is the maximum number of times a failed EDA send is retried
// before the job is permanently marked as 'error'.
const maxJobRetries = 3

// edaJob holds the data from the jobs table relevant for EDA processing.
type edaJob struct {
	id         uuid.UUID
	jobType    string
	payload    edaJobPayload
	retryCount int
}

type edaJobPayload struct {
	Process        string    `json:"process"`
	From           string    `json:"from"`
	To             string    `json:"to"`
	GemeinschaftID string    `json:"gemeinschaft_id"`
	ConversationID string    `json:"conversation_id"`
	XMLPayload     string    `json:"xml_payload"`
	EDAProcessID   uuid.UUID `json:"eda_process_id"`
	EegID          uuid.UUID `json:"eeg_id"`
}

// maxConcurrentSends bounds how many outbound EDA jobs are sent in parallel per
// poll cycle. The real defense against hammering one shared edanet.at account is
// reserveSMTPSlot's per-account pacing (see sendJob), not this limit — this only
// bounds overall wall-clock time when many independent-account jobs queue up.
const maxConcurrentSends = 3

// staleClaimAfter reclaims jobs stuck in 'processing' (e.g. after a worker crash
// mid-send) back into the claimable pool. Folded into claimPendingEDAJobs's query
// so it's re-checked every poll tick — no separate reaper process needed.
const staleClaimAfter = 5 * time.Minute

// processOutbound atomically claims pending EDA jobs and sends them with bounded
// concurrency. Each job's outcome is persisted individually (see
// processOneOutboundJob) rather than inside one long-lived transaction spanning the
// whole batch, so a crash mid-batch can no longer roll back an already-successful
// send's status update and risk resending a message edanet already received.
func (w *Worker) processOutbound(ctx context.Context) error {
	jobs, err := w.claimPendingEDAJobs(ctx, 10)
	if err != nil {
		return fmt.Errorf("claim jobs: %w", err)
	}
	if len(jobs) == 0 {
		return nil
	}

	sem := make(chan struct{}, maxConcurrentSends)
	var wg sync.WaitGroup
	for _, job := range jobs {
		job := job
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			w.processOneOutboundJob(ctx, job)
		}()
	}
	wg.Wait()
	return nil
}

// claimPendingEDAJobs atomically claims up to limit due EDA jobs in a single
// statement — implicitly atomic, row locks held only for this query's duration
// (vs. the previous design's one transaction held open across the whole batch's
// sequential sends). Also reclaims jobs stuck in 'processing' past staleClaimAfter.
func (w *Worker) claimPendingEDAJobs(ctx context.Context, limit int) ([]edaJob, error) {
	rows, err := w.db.Query(ctx, `
		UPDATE jobs SET status = 'processing', updated_at = now()
		WHERE id IN (
			SELECT id FROM jobs
			WHERE type LIKE 'eda.%'
			  AND ( (status = 'pending' AND next_attempt_at <= now())
			     OR (status = 'processing' AND updated_at < now() - $2::interval) )
			ORDER BY created_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, type, payload, retry_count
	`, limit, staleClaimAfter.String())
	if err != nil {
		return nil, fmt.Errorf("query jobs: %w", err)
	}
	defer rows.Close()

	var jobs []edaJob
	for rows.Next() {
		var j edaJob
		var payloadRaw []byte
		if err := rows.Scan(&j.id, &j.jobType, &payloadRaw, &j.retryCount); err != nil {
			return nil, fmt.Errorf("scan job: %w", err)
		}
		if err := json.Unmarshal(payloadRaw, &j.payload); err != nil {
			w.log.Warn("failed to decode job payload",
				"job_id", j.id,
				"error", err,
			)
			continue
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error: %w", err)
	}
	return jobs, nil
}

// backoffDuration computes the delay before the next retry attempt for a job that
// has just failed retryCount times, with up to 25% jitter to avoid synchronized
// retry storms. Only retryCount 1 and 2 are ever used in practice since
// maxJobRetries is 3 (the 3rd failure goes straight to permanent failure).
func backoffDuration(retryCount int) time.Duration {
	tiers := []time.Duration{1 * time.Minute, 5 * time.Minute}
	idx := retryCount - 1
	if idx < 0 {
		idx = 0
	} else if idx >= len(tiers) {
		idx = len(tiers) - 1
	}
	d := tiers[idx]
	return d + time.Duration(rand.Int63n(int64(d)/4))
}

// processOneOutboundJob sends a single claimed job and persists its outcome
// (sent / retry-pending / permanent failure) in its own short statement(s) — no
// shared transaction with other jobs in the batch, so this job's outcome durably
// survives even if a sibling goroutine or the process itself fails afterward.
func (w *Worker) processOneOutboundJob(ctx context.Context, job edaJob) {
	sentMsg, sendErr := w.sendJob(ctx, job)

	var eegIDArg *uuid.UUID
	if job.payload.EegID != uuid.Nil {
		id := job.payload.EegID
		eegIDArg = &id
	}
	var edaProcessIDArg *uuid.UUID
	if job.payload.EDAProcessID != uuid.Nil {
		id := job.payload.EDAProcessID
		edaProcessIDArg = &id
	}

	if sendErr == nil {
		// Send succeeded.
		w.log.Info("EDA job sent",
			"job_id", job.id,
			"process", job.payload.Process,
		)

		if _, err := w.db.Exec(ctx,
			`UPDATE jobs SET status = 'sent', updated_at = now() WHERE id = $1`,
			job.id,
		); err != nil {
			w.log.Error("failed to update job status to sent", "job_id", job.id, "error", err)
		}

		// Advance eda_process from 'pending' to 'sent' (don't overwrite a later status
		// like 'first_confirmed' that may have arrived via an inbound CPDocument in the same poll).
		if job.payload.EDAProcessID != uuid.Nil {
			if _, err := w.db.Exec(ctx,
				`UPDATE eda_processes SET status = 'sent', updated_at = now()
				 WHERE id = $1 AND status = 'pending'`,
				job.payload.EDAProcessID,
			); err != nil {
				w.log.Warn("failed to mark EDA process as sent",
					"process_id", job.payload.EDAProcessID,
					"error", err,
				)
			}
		}

		// Record sent message in eda_messages using the actual email subject.
		if _, err := w.db.Exec(ctx,
			`INSERT INTO eda_messages
			   (eeg_id, process, message_type, subject, body, direction, status, xml_payload, error_msg, from_address, to_address, eda_process_id, zaehlpunkt)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			eegIDArg,
			job.payload.Process,
			job.payload.Process,
			sentMsg.Subject,
			"",
			DirectionOutbound,
			StatusSent,
			job.payload.XMLPayload,
			"",
			job.payload.From,
			job.payload.To,
			edaProcessIDArg,
			extractZaehlpunkte(job.payload.XMLPayload),
		); err != nil {
			w.log.Warn("failed to record outbound eda_message", "job_id", job.id, "error", err)
		}
		return
	}

	// Send failed — apply retry logic.
	newRetryCount := job.retryCount + 1
	w.log.Error("failed to send EDA job",
		"job_id", job.id,
		"process", job.payload.Process,
		"attempt", newRetryCount,
		"max_retries", maxJobRetries,
		"error", sendErr,
	)

	if newRetryCount < maxJobRetries {
		// The claim already moved this job to 'processing' — flip it back to
		// 'pending' with an exponential backoff before the next attempt is due.
		next := time.Now().UTC().Add(backoffDuration(newRetryCount))
		if _, err := w.db.Exec(ctx,
			`UPDATE jobs SET status = 'pending', retry_count = $1, next_attempt_at = $2, updated_at = now() WHERE id = $3`,
			newRetryCount, next, job.id,
		); err != nil {
			w.log.Error("failed to update job retry_count", "job_id", job.id, "error", err)
		}
		w.log.Warn("EDA job will be retried",
			"job_id", job.id,
			"process", job.payload.Process,
			"next_attempt", newRetryCount+1,
			"next_attempt_at", next,
		)
		return
	}

	// Retries exhausted — permanently fail the job.
	w.log.Error("EDA job permanently failed after max retries",
		"job_id", job.id,
		"process", job.payload.Process,
	)

	if _, err := w.db.Exec(ctx,
		`UPDATE jobs SET status = 'error', retry_count = $1, updated_at = now() WHERE id = $2`,
		newRetryCount, job.id,
	); err != nil {
		w.log.Error("failed to update job status to error", "job_id", job.id, "error", err)
	}

	// Mark eda_process as error.
	if job.payload.EDAProcessID != uuid.Nil {
		if err := w.edaProcRepo.UpdateStatus(ctx, job.payload.EDAProcessID, "error", nil, sendErr.Error()); err != nil {
			w.log.Warn("failed to mark EDA process as error",
				"process_id", job.payload.EDAProcessID,
				"error", err,
			)
		} else {
			// Send error notification email to the EEG operator (non-blocking).
			if proc, lookupErr := w.edaProcRepo.GetByID(ctx, job.payload.EDAProcessID); lookupErr == nil {
				if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, proc.EegID); eegErr == nil {
					go w.sendEDAErrorNotification(ctx, proc, eeg)
				}
			}
		}
	}

	// Record permanent failure in eda_messages.
	// No real email subject exists since the send failed.
	subject := fmt.Sprintf("[SENDEFEHLER] %s %s", job.payload.Process, job.payload.GemeinschaftID)
	if _, err := w.db.Exec(ctx,
		`INSERT INTO eda_messages
		   (eeg_id, process, message_type, subject, body, direction, status, xml_payload, error_msg, from_address, to_address, eda_process_id, zaehlpunkt)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		eegIDArg,
		job.payload.Process,
		job.payload.Process,
		subject,
		"",
		DirectionOutbound,
		StatusError,
		job.payload.XMLPayload,
		sendErr.Error(),
		job.payload.From,
		job.payload.To,
		edaProcessIDArg,
		extractZaehlpunkte(job.payload.XMLPayload),
	); err != nil {
		w.log.Warn("failed to record failed outbound eda_message", "job_id", job.id, "error", err)
	}

	// Also move it to the eda_errors dead-letter table so it's visible on the
	// existing "Fehler" tab (GET .../eda/errors) — previously only inbound parse
	// failures and edanet-originated EDASendError responses landed there; a local
	// SMTP transport failure like this one was invisible unless the operator
	// happened to check the Prozesse tab or had invoice SMTP configured for the
	// error-notification email above.
	if err := w.edaErrorRepo.Create(ctx, &domain.EDAError{
		EegID:       eegIDArg,
		Direction:   DirectionOutbound,
		MessageType: job.payload.Process,
		Subject:     subject,
		RawContent:  job.payload.XMLPayload,
		ErrorMsg:    sendErr.Error(),
	}); err != nil {
		w.log.Warn("failed to persist EDA error record for outbound failure", "job_id", job.id, "error", err)
	}
}

// sendJob sends a single EDA job via the transport.
// For MAIL mode, creates a per-EEG MailTransport from the EEG's stored credentials.
// Returns the sent message (with Subject populated by the transport) and any error.
func (w *Worker) sendJob(ctx context.Context, job edaJob) (*types.Message, error) {
	msg := &types.Message{
		ID:             job.id.String(),
		Process:        job.payload.Process,
		Direction:      DirectionOutbound,
		From:           job.payload.From,
		To:             job.payload.To,
		GemeinschaftID: job.payload.GemeinschaftID,
		XMLPayload:     job.payload.XMLPayload,
		CreatedAt:      time.Now().UTC(),
	}

	tr := w.transport
	if w.transportMode == "MAIL" && job.payload.EegID != uuid.Nil {
		eeg, err := w.eegRepo.GetByIDInternal(ctx, job.payload.EegID)
		if err != nil || eeg == nil {
			return nil, fmt.Errorf("EEG %s not found for MAIL send: %w", job.payload.EegID, err)
		}
		// Per-EEG choice of the transport. A read error falls back to MAIL: that is
		// the pre-Ponton behaviour and never silently loses the message.
		edaTransport, terr := w.eegRepo.EdaTransport(ctx, job.payload.EegID)
		if terr != nil {
			w.log.Warn("eda transport lookup failed, using MAIL", "eeg_id", job.payload.EegID, "error", terr)
			edaTransport = repository.EdaTransportMail
		}
		if edaTransport == repository.EdaTransportPonton {
			if w.ponton == nil {
				return nil, fmt.Errorf("EEG %s is set to the PONTON transport but the worker has no Ponton configured (EDA_PONTON_URL)", eeg.Name)
			}
			return msg, w.ponton.Send(ctx, msg)
		}
		if err := w.reserveSMTPSlot(ctx, eeg.EDASmtpHost+"|"+eeg.EDASmtpUser); err != nil {
			return nil, fmt.Errorf("reserve SMTP slot: %w", err)
		}
		cfg := transport.MailConfig{
			IMAPHost:     eeg.EDAIMAPHost,
			IMAPUser:     eeg.EDAIMAPUser,
			IMAPPassword: eeg.EDAIMAPPassword,
			SMTPHost:     eeg.EDASmtpHost,
			SMTPUser:     eeg.EDASmtpUser,
			SMTPPassword: eeg.EDASmtpPassword,
			SMTPFrom:     eeg.EDASmtpFrom,
		}
		mt, err := transport.NewMailTransport(cfg, w.log)
		if err != nil {
			return nil, fmt.Errorf("EEG %s MAIL transport not configured: %w", eeg.Name, err)
		}
		tr = mt
	}

	if tr == nil {
		return nil, fmt.Errorf("no transport available for send (transportMode=%s)", w.transportMode)
	}
	return msg, tr.Send(ctx, msg)
}

// minSMTPSendGap is the minimum spacing enforced between two SMTP sends that share
// the same edanet.at account. Two EEGs on one shared Marktpartner mailbox sending
// back-to-back with no pacing is a plausible trigger for the gateway dropping the
// connection ("smtp new client: EOF") — this mitigates that regardless of how many
// jobs are sent concurrently.
const minSMTPSendGap = 3 * time.Second

// reserveSMTPSlot blocks until it is this caller's turn to send on the account
// identified by key (host+user), then reserves the next slot. Uses a reservation
// pattern (compute-and-store the next allowed time under the lock, sleep outside
// it) to avoid a read-sleep-write race between concurrent callers targeting the
// same account.
func (w *Worker) reserveSMTPSlot(ctx context.Context, key string) error {
	w.smtpRateMu.Lock()
	now := time.Now()
	next := now
	if last, ok := w.smtpNextSendAt[key]; ok && last.After(now) {
		next = last
	}
	w.smtpNextSendAt[key] = next.Add(minSMTPSendGap)
	w.smtpRateMu.Unlock()

	if wait := time.Until(next); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// processCMRevoke handles an inbound CMRevoke message:
//   - CM_REV_CUS (AUFHEBUNG_CCMS): customer revoked their own consent via the Netzbetreiber.
//   - CM_REV_IMP (AUFHEBUNG_CCMS_IMP / AUFHEBUNG_CCMI): Netzbetreiber revokes on its own
//     initiative — e.g. impossibility, or a Zählpunkt-Lieferantenwechsel resetting
//     third-party consents.
//
// Looks up the original EC_REQ_ONL process by ConsentID, marks it completed, sets
// abgemeldet_am on the meter point from the ConsentEnd date, and sends an operator
// notification for the involuntary variants. If no matching process exists (the
// Netzbetreiber revoked unsolicited, without us having sent our own CM_REV_SP), falls
// back to matching the meter point directly by Zählpunkt + ConsentId — see
// processCMRevokeUnsolicited.
// Returns the EEG ID so the caller can tag the stored message.
func (w *Worker) processCMRevoke(ctx context.Context, msgID uuid.UUID, msg *types.Message) (uuid.UUID, error) {
	result, err := edaxml.ParseCMRevoke(msg.XMLPayload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("parse CMRevoke: %w", err)
	}

	isIMP := result.MessageCode == "AUFHEBUNG_CCMS_IMP" || result.MessageCode == "AUFHEBUNG_CCMI"

	// The ConsentID in the CMRevoke references the ConversationID of the original process.
	consentID := result.ConsentID
	if consentID == "" {
		// Fall back to the message's own ConversationID.
		consentID = result.ConversationID
	}
	if consentID == "" {
		w.log.Warn("CMRevoke has no ConsentID or ConversationID — cannot match process",
			"message_code", result.MessageCode,
			"metering_point", result.MeteringPoint,
		)
		return uuid.Nil, nil
	}

	// Re-add UUID hyphens if the ID was stripped in the XML.
	convID := consentID
	if len(convID) == 32 {
		convID = convID[:8] + "-" + convID[8:12] + "-" + convID[12:16] + "-" + convID[16:20] + "-" + convID[20:]
	}

	proc, err := w.edaProcRepo.GetByConversationID(ctx, convID)
	if err != nil {
		// No matching outbound process — this is an unsolicited revoke initiated by the
		// Netzbetreiber (e.g. Zählpunkt-Lieferantenwechsel), not a confirmation of our
		// own CM_REV_SP. Fall back to matching the meter point directly.
		return w.processCMRevokeUnsolicited(ctx, msgID, result, isIMP)
	}

	if err := w.edaMsgRepo.UpdateProcessID(ctx, msgID, proc.ID); err != nil {
		w.log.Warn("CMRevoke: failed to set eda_process_id", "id", msgID, "process_id", proc.ID, "error", err)
	}

	now := time.Now().UTC()
	errMsg := "Zustimmung durch Kunden widerrufen (CM_REV_CUS)"
	if isIMP {
		errMsg = fmt.Sprintf("Anmeldung durch Netzbetreiber aufgehoben (%s): %s", result.MessageCode, result.ReasonText())
	}
	if err := w.edaProcRepo.UpdateStatus(ctx, proc.ID, "completed", &now, errMsg); err != nil {
		return uuid.Nil, fmt.Errorf("update EDA process status after CMRevoke: %w", err)
	}

	// Set abgemeldet_am on the meter point using the ConsentEnd date from the message.
	// A failure here must surface as an error (routing the message to the eda_errors
	// dead-letter table) rather than being logged and swallowed — otherwise the message
	// is marked "processed" despite the deregistration never having been applied, and
	// nothing about the member/meter-point view will indicate anything went wrong.
	if result.ConsentEnd != "" && proc.MeterPointID != nil && *proc.MeterPointID != uuid.Nil {
		consentEndDate, ok := result.ConsentEndDate()
		if !ok {
			return uuid.Nil, fmt.Errorf("CMRevoke: invalid ConsentEnd %q", result.ConsentEnd)
		}
		if err := w.meterPointRepo.UpdateAbgemeldetAm(ctx, *proc.MeterPointID, proc.EegID, proc.Zaehlpunkt, consentEndDate.UTC(), errMsg, "eda"); err != nil {
			return uuid.Nil, fmt.Errorf("CMRevoke: set abgemeldet_am on meter point %s: %w", *proc.MeterPointID, err)
		}
		w.log.Info("CMRevoke: abgemeldet_am set on meter point",
			"meter_point_id", *proc.MeterPointID,
			"consent_end", result.ConsentEnd,
		)
	}

	w.log.Info("CMRevoke: EDA process marked completed",
		"process_id", proc.ID,
		"message_code", result.MessageCode,
		"consent_id", consentID,
		"metering_point", result.MeteringPoint,
		"consent_end", result.ConsentEnd,
	)

	// For the involuntary variants (NB-initiated): notify the operator.
	if isIMP {
		proc.Status = "completed"
		proc.ErrorMsg = errMsg
		if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, proc.EegID); eegErr == nil {
			go w.sendEDAErrorNotification(context.WithoutCancel(ctx), proc, eeg)
		}
	}

	return proc.EegID, nil
}

// processCMRevokeUnsolicited handles a CMRevoke for which no matching outbound
// eda_process exists — the Netzbetreiber revoked consent on its own initiative
// (e.g. a Zählpunkt-Lieferantenwechsel resets EEG participation consent, or the meter no
// longer provides quarter-hour values) or the customer withdrew it at the Netzbetreiber,
// rather than confirming a CM_REV_SP we sent. Matches the meter point directly by Zählpunkt,
// verified against the stored ConsentId to avoid acting on a stale/unrelated message.
//
// Every outcome reaches the operator by mail: a revoke that cannot be matched, one whose end
// date cannot be read, and both the Netzbetreiber- and the customer-initiated variant. The
// open EC_REQ_ONL of the Zählpunkt is closed as well — left on 'confirmed', it made
// HasOpenRegistration refuse every new Anmeldung.
func (w *Worker) processCMRevokeUnsolicited(ctx context.Context, msgID uuid.UUID, result *edaxml.CMRevokeDoc, isIMP bool) (uuid.UUID, error) {
	mp, err := w.meterPointRepo.GetByZaehlpunkt(ctx, result.MeteringPoint)
	if err != nil || mp.ConsentID == "" || mp.ConsentID != result.ConsentID {
		w.log.Warn("CMRevoke: no matching EDA process or meter point found",
			"message_code", result.MessageCode,
			"consent_id", result.ConsentID,
			"metering_point", result.MeteringPoint,
		)
		storedConsentID := ""
		if err == nil {
			storedConsentID = mp.ConsentID
		}
		w.notifyUnmatchedRevoke(ctx, result, storedConsentID)
		return uuid.Nil, nil
	}

	reason := result.ReasonText()

	var abgemeldetAm *time.Time
	if consentEndDate, ok := result.ConsentEndDate(); ok {
		end := effectiveRevokeEnd(consentEndDate, mp.RegistriertSeit)
		// A failed write must surface as an error (eda_errors dead-letter) rather than
		// being swallowed — otherwise the message is marked "processed" although the
		// deregistration was never applied.
		if err := w.meterPointRepo.UpdateAbgemeldetAm(ctx, mp.ID, mp.EegID, mp.Zaehlpunkt, end, reason, "eda"); err != nil {
			return uuid.Nil, fmt.Errorf("CMRevoke: set abgemeldet_am (unsolicited) on meter point %s: %w", mp.ID, err)
		}
		abgemeldetAm = &end
		w.log.Info("CMRevoke: abgemeldet_am set on meter point (unsolicited revoke)",
			"meter_point_id", mp.ID, "message_code", result.MessageCode,
			"consent_end", result.ConsentEnd, "abgemeldet_am", end.Format("2006-01-02"), "reason", reason)
	} else {
		// Unreadable ConsentEnd: do not deregister, but still tell the operator.
		w.log.Warn("CMRevoke: unsolicited revoke without a readable ConsentEnd — Zählpunkt not deregistered",
			"meter_point_id", mp.ID, "metering_point", result.MeteringPoint, "consent_end", result.ConsentEnd)
	}

	errMsg := fmt.Sprintf("Anmeldung durch Netzbetreiber aufgehoben (%s): %s", result.MessageCode, reason)
	if !isIMP {
		errMsg = fmt.Sprintf("Zustimmung beim Netzbetreiber widerrufen (%s)", result.MessageCode)
	}
	closed, err := w.edaProcRepo.CloseOpenRegistrations(ctx, mp.EegID, mp.Zaehlpunkt, errMsg)
	if err != nil {
		w.log.Warn("CMRevoke: failed to close open registration", "meter_point_id", mp.ID, "error", err)
	} else if len(closed) > 0 {
		w.linkMessageToProcess(ctx, msgID, closed[0])
		w.log.Info("CMRevoke: open registration closed", "meter_point_id", mp.ID, "process_ids", closed)
	}

	if eeg, eegErr := w.eegRepo.GetByIDInternal(ctx, mp.EegID); eegErr == nil {
		go w.sendRevokeNotice(context.WithoutCancel(ctx), mp, eeg, result, isIMP, abgemeldetAm, len(closed))
	}

	return mp.EegID, nil
}

// sendEDAErrorNotification emails the EEG operator when an EDA process reaches
// status "error" or "rejected". Called in a goroutine, non-blocking.
// It is idempotent: if error_notification_sent_at is already set the email is skipped.
func (w *Worker) sendEDAErrorNotification(ctx context.Context, proc *domain.EDAProcess, eeg *domain.EEG) {
	// A failed Teilnahmefaktor-Änderung also concerns the member who asked for it
	// (own idempotency via customer_notified_at, independent of the operator mail).
	w.sendFactorChangeFailedToMember(ctx, proc, eeg)

	if proc.ErrorNotificationSentAt != nil {
		// Notification already sent for this process — skip.
		return
	}
	if eeg.SMTPHost == "" || eeg.SMTPFrom == "" {
		w.log.Warn("EDA error notification: no SMTP configured for EEG — skipping",
			"eeg_id", eeg.ID,
			"process_id", proc.ID,
		)
		return
	}

	subject := fmt.Sprintf("[EDA Fehler] %s für %s – %s", proc.ProcessType, proc.Zaehlpunkt, proc.Status)
	errDetails := proc.ErrorMsg
	if errDetails == "" {
		errDetails = "(keine Fehlermeldung)"
	}

	// Spell out the ResponseCode(s) in plain German, same as the "Bedeutung" shown
	// per process on the EDA/Prozesse page (web/lib/eda-error-codes.ts) — the raw
	// gateway string alone ("response_code=56") means little to an EEG operator.
	codesRow := ""
	if codes := responsecodes.Parse(proc.ErrorMsg); len(codes) > 0 {
		var labels strings.Builder
		for i, c := range codes {
			if i > 0 {
				labels.WriteString("<br>")
			}
			fmt.Fprintf(&labels, "Code %s: %s", c.Code, c.Label)
		}
		codesRow = fmt.Sprintf(`
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Bedeutung</td>
      <td style="padding: 6px 12px;">%s</td></tr>`, labels.String())
	}

	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #dc2626;">EDA-Prozess fehlgeschlagen</h2>
<p>Ein EDA-Prozess für die Energiegemeinschaft <strong>%s</strong> ist fehlgeschlagen.</p>
<table style="border-collapse: collapse; width: 100%%; font-size: 14px;">
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600; width: 40%%;">Prozesstyp</td>
      <td style="padding: 6px 12px;">%s</td></tr>
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Zählpunkt</td>
      <td style="padding: 6px 12px;"><code>%s</code></td></tr>
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Status</td>
      <td style="padding: 6px 12px; color: #dc2626; font-weight: 600;">%s</td></tr>
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Fehlermeldung</td>
      <td style="padding: 6px 12px;">%s</td></tr>%s
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Prozess-ID</td>
      <td style="padding: 6px 12px; font-size: 12px; color: #64748b;">%s</td></tr>
</table>
<p style="margin-top: 24px;">Bitte prüfen Sie den Prozess in der EDA-Verwaltung und leiten Sie ggf. eine Korrektur ein.</p>
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Diese Nachricht wurde automatisch generiert.</p>
</body>
</html>`, eeg.DisplayNameOrName(), proc.ProcessType, proc.Zaehlpunkt, proc.Status, errDetails, codesRow, proc.ID)

	var msgBuilder strings.Builder
	msgBuilder.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, subject))
	msgBuilder.WriteString("MIME-Version: 1.0\r\n")
	msgBuilder.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msgBuilder.WriteString("\r\n")
	msgBuilder.WriteString(htmlBody)

	smtpCfgEDA := invoicepkg.SMTPConfigFromEEG(eeg)
	waitNoticeSlot()
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfgEDA, eeg.ID, "eda_error", eeg.SMTPFrom, subject, nil, nil, []byte(msgBuilder.String())); err != nil {
		w.log.Warn("EDA error notification email failed",
			"process_id", proc.ID,
			"eeg_id", eeg.ID,
			"error", err,
		)
		return
	}
	w.log.Info("EDA error notification sent",
		"process_id", proc.ID,
		"process_type", proc.ProcessType,
		"zaehlpunkt", proc.Zaehlpunkt,
		"status", proc.Status,
	)

	if err := w.edaProcRepo.SetErrorNotificationSent(ctx, proc.ID); err != nil {
		w.log.Warn("failed to set error_notification_sent_at",
			"process_id", proc.ID,
			"error", err,
		)
	}
}

// notifyDirectionMismatch alerts the EEG operator when a Zählpunkt's incoming CR_MSG OBIS
// schema doesn't match its stored Energierichtung — a strong signal that the meter point was
// registered with the wrong direction (e.g. a prosumer's two Zählpunkte swapped during
// onboarding, or during a manual EDA re-registration; see detectSchemaDirection). Idempotent
// per meter point via direction_mismatch_notified_at.
func (w *Worker) notifyDirectionMismatch(ctx context.Context, mp *domain.MeterPoint, detectedDirection string) {
	// Re-check idempotency close to send time — another goroutine may already be sending.
	notifiedAt, err := w.meterPointRepo.GetDirectionMismatchNotifiedAt(ctx, mp.ID)
	if err != nil {
		w.log.Warn("direction mismatch notify: lookup failed", "meter_point_id", mp.ID, "error", err)
		return
	}
	if notifiedAt != nil {
		return
	}
	eeg, err := w.eegRepo.GetByIDInternal(ctx, mp.EegID)
	if err != nil || eeg.SMTPHost == "" || eeg.SMTPFrom == "" || eeg.IsDemo {
		return
	}
	memberName := ""
	if member, mErr := w.memberRepo.GetByID(ctx, mp.MemberID); mErr == nil {
		memberName = member.Name1
		if member.Name2 != "" {
			memberName = member.Name2 + " " + member.Name1
		}
	}

	subject := fmt.Sprintf("[EDA Hinweis] Zählpunkt %s: Energierichtung stimmt evtl. nicht", mp.Zaehlpunkt)
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #b45309;">Mögliche Zählpunkt-Verwechslung</h2>
<p>Für den Zählpunkt <strong><code>%s</code></strong> (Energiegemeinschaft <strong>%s</strong>%s) sind vom Netzbetreiber Messdaten eingetroffen, deren Format nicht zur bei uns hinterlegten Energierichtung passt.</p>
<table style="border-collapse: collapse; width: 100%%; font-size: 14px;">
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600; width: 40%%;">Bei uns hinterlegt</td>
      <td style="padding: 6px 12px;">%s</td></tr>
  <tr><td style="padding: 6px 12px; background: #f1f5f9; font-weight: 600;">Laut empfangenen Messdaten</td>
      <td style="padding: 6px 12px; color: #b45309; font-weight: 600;">%s</td></tr>
</table>
<p style="margin-top: 16px;">Das deutet darauf hin, dass dieser Zählpunkt mit der falschen Energierichtung angemeldet wurde — z.B. weil bei einem Mitglied mit zwei Zählpunkten (Verbrauch + Einspeisung) die beiden vertauscht wurden. Bitte prüfen und ggf. die Energierichtung in den Zählpunkt-Stammdaten korrigieren.</p>
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Diese Nachricht wurde automatisch generiert und wird pro Zählpunkt nur einmal versendet.</p>
</body>
</html>`, mp.Zaehlpunkt, eeg.DisplayNameOrName(), func() string {
		if memberName != "" {
			return ", " + memberName
		}
		return ""
	}(), mp.Energierichtung, detectedDirection)

	var msgBuilder strings.Builder
	msgBuilder.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), eeg.SMTPFrom, subject))
	msgBuilder.WriteString("MIME-Version: 1.0\r\n")
	msgBuilder.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msgBuilder.WriteString("\r\n")
	msgBuilder.WriteString(htmlBody)

	smtpCfg := invoicepkg.SMTPConfigFromEEG(eeg)
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfg, eeg.ID, "eda_direction_mismatch", eeg.SMTPFrom, subject, nil, nil, []byte(msgBuilder.String())); err != nil {
		w.log.Warn("direction mismatch notification email failed", "meter_point_id", mp.ID, "error", err)
		return
	}
	w.log.Info("direction mismatch notification sent",
		"meter_point_id", mp.ID,
		"zaehlpunkt", mp.Zaehlpunkt,
		"stored_direction", mp.Energierichtung,
		"detected_direction", detectedDirection,
	)

	if err := w.meterPointRepo.SetDirectionMismatchNotified(ctx, mp.ID); err != nil {
		w.log.Warn("failed to set direction_mismatch_notified_at", "meter_point_id", mp.ID, "error", err)
	}
}

// sendSmartmeterInfoEmail notifies the member that their meter is not yet remotely readable
// and that the Netzbetreiber is obligated to install a smart meter within 2 months (§16e ElWOG).
// Called in a goroutine when ANTWORT_ECON contains response code 182.
// Idempotent: skips if customer_notified_at is already set.
func (w *Worker) sendSmartmeterInfoEmail(ctx context.Context, proc *domain.EDAProcess, portalApprovalURL string) {
	if proc.MeterPointID == nil || *proc.MeterPointID == uuid.Nil {
		return
	}
	mp, err := w.meterPointRepo.GetByID(ctx, *proc.MeterPointID)
	if err != nil {
		w.log.Warn("smartmeter info email: meter point not found", "meter_point_id", *proc.MeterPointID, "error", err)
		return
	}
	member, err := w.memberRepo.GetByID(ctx, mp.MemberID)
	if err != nil || member.Email == "" {
		w.log.Warn("smartmeter info email: member not found or no email", "member_id", mp.MemberID, "error", err)
		return
	}
	eeg, err := w.eegRepo.GetByIDInternal(ctx, proc.EegID)
	if err != nil || eeg.SMTPHost == "" {
		return // no SMTP configured — skip silently
	}
	if eeg.IsDemo {
		return
	}

	// Re-check idempotency: another goroutine may have already sent the notification.
	freshProc, err := w.edaProcRepo.GetByID(ctx, proc.ID)
	if err == nil && freshProc.CustomerNotifiedAt != nil {
		return
	}

	memberName := member.FullName()

	portalSection := ""
	if portalApprovalURL != "" {
		portalSection = fmt.Sprintf(`<p>Falls Sie die Zustimmung zur Datenfreigabe noch nicht erteilt haben, können Sie dies über das Portal Ihres Netzbetreibers nachholen:</p>
<p><a href="%s" style="color: #1e40af;">%s</a></p>`, portalApprovalURL, portalApprovalURL)
	}

	subject := fmt.Sprintf("Ihre Anmeldung bei %s – Hinweis zum intelligenten Messgerät", eeg.DisplayNameOrName())
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #1e40af;">Ihre Anmeldung wird bearbeitet</h2>
<p>Liebe(r) %s,</p>
<p>Ihre Anmeldung für den Zählpunkt <strong><code>%s</code></strong> bei der Energiegemeinschaft <strong>%s</strong> wurde vom Netzbetreiber entgegengenommen.</p>
<p>Ihr Zählpunkt verfügt derzeit noch über <strong>kein fernauslesbares intelligentes Messgerät</strong> (Smartmeter). Das ist kein Problem — gemäß <strong>§&nbsp;16e ElWOG</strong> ist Ihr Netzbetreiber verpflichtet, innerhalb von <strong>2&nbsp;Monaten</strong> ein intelligentes Messgerät einzubauen.</p>
<p>Sobald der Smartmeter installiert und Ihre Zustimmung zur Datenfreigabe vorliegt, wird Ihre Teilnahme an der Energiegemeinschaft automatisch aktiv. Sie erhalten dann eine weitere Bestätigungs-E-Mail.</p>
%s
<p style="color: #475569; font-size: 14px;"><strong>Sie müssen derzeit nichts weiter unternehmen.</strong></p>
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Bei Fragen wenden Sie sich bitte direkt an die Energiegemeinschaft <strong>%s</strong>.</p>
</body>
</html>`, memberName, proc.Zaehlpunkt, eeg.DisplayNameOrName(), portalSection, eeg.DisplayNameOrName())

	var msgBuilder strings.Builder
	msgBuilder.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), member.Email, subject))
	msgBuilder.WriteString("MIME-Version: 1.0\r\n")
	msgBuilder.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msgBuilder.WriteString("\r\n")
	msgBuilder.WriteString(htmlBody)

	memID := member.ID
	smtpCfg := invoicepkg.SMTPConfigFromEEG(eeg)
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfg, eeg.ID, "eda_smartmeter_info", member.Email, subject, &memID, nil, []byte(msgBuilder.String())); err != nil {
		w.log.Warn("smartmeter info email failed", "member_id", member.ID, "error", err)
		return
	}
	w.log.Info("smartmeter info email sent (§16e ElWOG)", "member_id", member.ID, "zaehlpunkt", proc.Zaehlpunkt)

	if err := w.edaProcRepo.SetCustomerNotified(ctx, proc.ID); err != nil {
		w.log.Warn("failed to set customer_notified_at", "process_id", proc.ID, "error", err)
	}
}

// ResendConfirmationEmails re-sends the Anmeldung confirmation email for the
// given EDA process IDs. Intended for operator recovery after missed ABSCHLUSS_ECON.
// Only processes of type EC_REQ_ONL / EC_EINZEL_ANM with a linked meter point are handled.
func (w *Worker) ResendConfirmationEmails(ctx context.Context, processIDs []uuid.UUID) []error {
	var errs []error
	for _, id := range processIDs {
		proc, err := w.edaProcRepo.GetByID(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Errorf("process %s not found: %w", id, err))
			continue
		}
		if proc.MeterPointID == nil || *proc.MeterPointID == uuid.Nil {
			errs = append(errs, fmt.Errorf("process %s has no meter_point_id", id))
			continue
		}
		mp, err := w.meterPointRepo.GetByID(ctx, *proc.MeterPointID)
		if err != nil {
			errs = append(errs, fmt.Errorf("meter point for process %s not found: %w", id, err))
			continue
		}
		confirmedDate := time.Time{}
		if mp.RegistriertSeit != nil {
			confirmedDate = *mp.RegistriertSeit
		}
		w.sendAnmeldungConfirmationEmail(ctx, *proc.MeterPointID, proc.EegID, proc.Zaehlpunkt, confirmedDate)
		w.log.Info("ResendConfirmationEmails: sent", "process_id", id, "zaehlpunkt", proc.Zaehlpunkt)
	}
	return errs
}

// sendAnmeldungConfirmationEmail notifies the member that their Zählpunkt has
// been confirmed by the Netzbetreiber. Called in a goroutine after ABSCHLUSS_ECON.
func (w *Worker) sendAnmeldungConfirmationEmail(ctx context.Context, meterPointID, eegID uuid.UUID, zaehlpunkt string, confirmedDate time.Time) {
	mp, err := w.meterPointRepo.GetByID(ctx, meterPointID)
	if err != nil {
		w.log.Warn("anmeldung email: meter point not found", "meter_point_id", meterPointID, "error", err)
		return
	}
	member, err := w.memberRepo.GetByID(ctx, mp.MemberID)
	if err != nil || member.Email == "" {
		w.log.Warn("anmeldung email: member not found or no email", "member_id", mp.MemberID, "error", err)
		return
	}
	eeg, err := w.eegRepo.GetByIDInternal(ctx, eegID)
	if err != nil || eeg.SMTPHost == "" {
		return // no SMTP configured — skip silently
	}

	dateStr := ""
	if !confirmedDate.IsZero() {
		dateStr = confirmedDate.Format("02.01.2006")
	}
	dateLine := ""
	if dateStr != "" {
		dateLine = fmt.Sprintf(`<p>Ihr Zählpunkt ist ab <strong>%s</strong> aktiv.</p>`, dateStr)
	}

	portalSection := fmt.Sprintf(`<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p>Im <strong>Mitglieder-Portal</strong> können Sie Ihre Energiedaten und Rechnungen jederzeit einsehen:</p>
<p><a href="%s/portal" style="color: #1e40af;">%s/portal</a></p>`, eeg.PortalBaseURL, eeg.PortalBaseURL)

	subject := fmt.Sprintf("Ihr Zählpunkt %s wurde von %s bestätigt", zaehlpunkt, eeg.DisplayNameOrName())
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px; color: #1e293b;">
<h2 style="color: #1e40af;">Zählpunkt erfolgreich angemeldet</h2>
<p>Liebe(r) %s,</p>
<p>Ihr Zählpunkt <strong><code>%s</code></strong> wurde vom Netzbetreiber bestätigt und ist nun in der Energiegemeinschaft <strong>%s</strong> aktiv.</p>
%s
<p style="color: #475569; font-size: 14px;">Die Verrechnung der gemeinschaftlich erzeugten Energie beginnt ab dem bestätigten Datum automatisch.</p>
%s
<hr style="border: none; border-top: 1px solid #e2e8f0; margin: 24px 0;">
<p style="color: #94a3b8; font-size: 12px;">Bei Fragen wenden Sie sich bitte direkt an die Energiegemeinschaft.</p>
</body>
</html>`, member.Name1, zaehlpunkt, eeg.DisplayNameOrName(), dateLine, portalSection)

	var msgBuilder strings.Builder
	msgBuilder.WriteString(mailutil.Headers(mailutil.FormatAddress(eeg.DisplayNameOrName(), eeg.SMTPFrom), member.Email, subject))
	msgBuilder.WriteString("MIME-Version: 1.0\r\n")
	msgBuilder.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	msgBuilder.WriteString("\r\n")
	msgBuilder.WriteString(htmlBody)

	memID := member.ID
	smtpCfgConf := invoicepkg.SMTPConfigFromEEG(eeg)
	if err := invoicepkg.SendLogged(ctx, w.emailLogRepo, smtpCfgConf, eeg.ID, "eda_confirmation", member.Email, subject, &memID, nil, []byte(msgBuilder.String())); err != nil {
		w.log.Warn("anmeldung confirmation email failed", "member_id", member.ID, "error", err)
	} else {
		w.log.Info("anmeldung confirmation email sent", "member_id", member.ID, "zaehlpunkt", zaehlpunkt)
	}
}

// shareTypeOrDefault returns the ShareType recorded on the EDA process (what was
// actually sent as ECType); processes created before ShareType was derived from the
// Gemeinschaftstyp may have it empty.
// factorValidFrom is the day a confirmed Teilnahmefaktor takes effect: the date requested
// in the process, or now for processes without one.
func factorValidFrom(requested *time.Time, now time.Time) time.Time {
	if requested != nil && !requested.IsZero() {
		return *requested
	}
	return now
}

func shareTypeOrDefault(s string) string {
	if s == "" {
		return "GC"
	}
	return s
}
