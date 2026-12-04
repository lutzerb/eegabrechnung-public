package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/eda/types"
)

// PontonConfig configures the PONTON X/P transport.
//
// The transport talks to the Http Adapter of a PONTON X/P Messenger
// (Messenger documentation, chapter "Http Adapter"). The Messenger itself does
// the AS4 packaging, the Energylink XML signature/encryption and the exchange
// with the EDA market platform; this side only hands over plain MaKo XML and
// fetches the decrypted inbound documents.
type PontonConfig struct {
	// BaseURL is the root of the Http Adapter including the "/httpadapter" path,
	// e.g. "http://ponton-xp:8081/httpadapter". The port is the one of the
	// Server Connector with service HTTP_ADAPTER.
	BaseURL string
	// Username/Password of a Messenger user with the HTTP-Adapter role
	// (HTTP Basic authentication).
	Username string
	Password string
	// SendTypeHeaders additionally sends X-MessageType / X-MessageVersion derived
	// from the edanet Prozess-Id (e.g. CM_REV_SP_01.30 → CM_REV_SP / 01.30).
	// Off by default: the Messenger then identifies the document by its XML
	// namespace/root element, which is what the EDA SchemaSets are built for.
	SendTypeHeaders bool
	// MaxPerPoll caps how many inbound documents one Poll fetches (default 200).
	MaxPerPoll int
	// Timeout per HTTP request (default 30s).
	Timeout time.Duration
}

// PontonTransport implements types.Transport on top of the PONTON X/P Http Adapter.
type PontonTransport struct {
	cfg    PontonConfig
	base   string
	client *http.Client
	log    *slog.Logger

	mu sync.Mutex
	// pendingConfirm is the X-Id of the last inbound document handed to the
	// worker. The Http Adapter keeps delivering a document until the next
	// request carries its id in X-LastId ("X-DeleteAfterConfirmation" mode), so
	// we confirm it at the start of the following Poll — i.e. after the worker
	// had the chance to store it. A crash in between only causes a redelivery,
	// which the worker drops via its MessageID de-duplication.
	pendingConfirm string
}

// NewPontonTransport creates a PontonTransport.
func NewPontonTransport(cfg PontonConfig, log *slog.Logger) (*PontonTransport, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("EDA_PONTON_URL is required for PONTON transport")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("EDA_PONTON_URL %q is not a valid http(s) URL", cfg.BaseURL)
	}
	if cfg.MaxPerPoll <= 0 {
		cfg.MaxPerPoll = 200
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &PontonTransport{
		cfg:    cfg,
		base:   base,
		client: &http.Client{Timeout: cfg.Timeout},
		log:    log,
	}, nil
}

// BaseURL returns the configured Http Adapter root (for logging).
func (t *PontonTransport) BaseURL() string { return t.base }

// pontonPartyID reduces an EDA address to the bare Marktpartner-ID the Messenger
// knows as "Backend Partner ID" ("RC105970@edanet.at" → "RC105970").
func pontonPartyID(addr string) string {
	addr = strings.TrimSpace(addr)
	if i := strings.IndexByte(addr, '@'); i > 0 {
		addr = addr[:i]
	}
	return strings.ToUpper(addr)
}

// splitProzessID splits an edanet Prozess-Id ("CM_REV_SP_01.30") into message
// type and version ("CM_REV_SP", "01.30").
func splitProzessID(id string) (typ, version string) {
	i := strings.LastIndexByte(id, '_')
	if i <= 0 || i == len(id)-1 {
		return id, ""
	}
	return id[:i], id[i+1:]
}

func (t *PontonTransport) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, t.base+path, body)
	if err != nil {
		return nil, err
	}
	if t.cfg.Username != "" {
		req.SetBasicAuth(t.cfg.Username, t.cfg.Password)
	}
	return req, nil
}

// Send hands one outbound MaKo XML document to the Messenger
// (POST /httpadapter/outbound). Sender and receiver are the Backend Partner IDs
// of the local partner (the EEG's Marktpartner-ID) and of the remote partner
// (the Netzbetreiber, "AT…").
func (t *PontonTransport) Send(ctx context.Context, msg *types.Message) error {
	sender := pontonPartyID(msg.From)
	receiver := pontonPartyID(msg.To)
	if sender == "" || receiver == "" {
		return fmt.Errorf("ponton send: sender (%q) and receiver (%q) Marktpartner-ID are required", msg.From, msg.To)
	}

	prozessID := resolveProzessID(msg.Process, time.Now())
	if prozessID == "" {
		prozessID = msg.Process
	}
	// Stable ID from the caller (the job UUID) so retries reuse the same MessageId.
	msgID := msg.ID
	if _, err := uuid.Parse(msgID); err != nil {
		msgID = uuid.NewString()
	}

	req, err := t.newRequest(ctx, http.MethodPost, "/outbound", bytes.NewReader([]byte(msg.XMLPayload)))
	if err != nil {
		return fmt.Errorf("ponton send: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=UTF-8")
	req.Header.Set("X-MessageId", msgID)
	req.Header.Set("X-BackendSenderId", sender)
	req.Header.Set("X-BackendReceiverId", receiver)
	req.Header.Set("X-Filename", fmt.Sprintf("%s_%s.xml", prozessID, msgID))
	if t.cfg.SendTypeHeaders {
		typ, ver := splitProzessID(prozessID)
		req.Header.Set("X-MessageType", typ)
		if ver != "" {
			req.Header.Set("X-MessageVersion", ver)
		}
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("ponton send: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK:
		// 204 = processed by the Messenger and queued for transmission.
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("ponton send: HTTP 401 — user rejected by the Http Adapter (check EDA_PONTON_USER/PASSWORD and the HTTP-Adapter role)")
	default:
		return fmt.Errorf("ponton send: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	// Same shape as the edanet mail subject, so the stored message subject keeps
	// its meaning (e.g. to match EDASendError references) across transports.
	msg.Subject = fmt.Sprintf("[%s MessageId=%s]", prozessID, msgID)
	t.log.Info("EDA message handed to Ponton Messenger",
		"process", msg.Process,
		"sender", sender,
		"receiver", receiver,
		"message_id", msgID,
		"gemeinschaft_id", msg.GemeinschaftID,
	)
	return nil
}

// Poll fetches the queued inbound documents (GET /httpadapter/inbound) until the
// Http Adapter reports 404 (queue empty) or MaxPerPoll is reached.
func (t *PontonTransport) Poll(ctx context.Context) ([]*types.Message, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var msgs []*types.Message
	for len(msgs) < t.cfg.MaxPerPoll {
		req, err := t.newRequest(ctx, http.MethodGet, "/inbound", nil)
		if err != nil {
			return msgs, fmt.Errorf("ponton poll: build request: %w", err)
		}
		req.Header.Set("X-DeleteAfterConfirmation", "true")
		if t.pendingConfirm != "" {
			req.Header.Set("X-LastId", t.pendingConfirm)
		}

		resp, err := t.client.Do(req)
		if err != nil {
			return t.pollFailed(msgs, fmt.Errorf("ponton poll: %w", err))
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxMailBytes))
		resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusNotFound:
			// Queue empty; the request also confirmed the previous document.
			t.pendingConfirm = ""
			if len(msgs) > 0 {
				t.log.Info("Ponton inbound poll complete", "messages_received", len(msgs))
			}
			return msgs, nil
		case http.StatusOK:
		case http.StatusUnauthorized:
			return t.pollFailed(msgs, fmt.Errorf("ponton poll: HTTP 401 — user rejected by the Http Adapter (check EDA_PONTON_USER/PASSWORD and the HTTP-Adapter role)"))
		default:
			return t.pollFailed(msgs, fmt.Errorf("ponton poll: HTTP %d: %s", resp.StatusCode, truncate(string(body), 200)))
		}
		if readErr != nil {
			// Do not advance X-LastId: the document is delivered again next time.
			return t.pollFailed(msgs, fmt.Errorf("ponton poll: read body: %w", readErr))
		}

		xID := resp.Header.Get("X-Id")
		messageID := resp.Header.Get("X-MessageId")
		if messageID == "" {
			if xID != "" {
				messageID = "ponton-" + xID
			} else {
				messageID = uuid.NewString()
			}
		}
		msgs = append(msgs, t.toMessage(messageID, strings.TrimSpace(string(body))))
		if xID == "" {
			// Without an id the Messenger cannot be told to drop it; it would be
			// delivered again forever. Stop here and surface it.
			t.log.Warn("Ponton inbound document without X-Id header; cannot confirm", "message_id", messageID)
			return msgs, nil
		}
		t.pendingConfirm = xID
	}
	t.log.Info("Ponton inbound poll reached MaxPerPoll", "messages_received", len(msgs))
	return msgs, nil
}

// pollFailed returns the documents fetched so far together with the error only
// when nothing was fetched; otherwise the error is logged and the partial batch
// is returned so already-confirmed documents are not lost.
func (t *PontonTransport) pollFailed(msgs []*types.Message, err error) ([]*types.Message, error) {
	if len(msgs) == 0 {
		return nil, err
	}
	t.log.Warn("Ponton inbound poll interrupted", "error", err, "messages_received", len(msgs))
	return msgs, nil
}

func (t *PontonTransport) toMessage(messageID, xmlBody string) *types.Message {
	if xmlBody == "" {
		return &types.Message{
			ID:         messageID,
			Process:    types.ProcessParseError,
			Direction:  types.DirectionInbound,
			XMLPayload: "(empty Ponton message body)",
			CreatedAt:  time.Now().UTC(),
		}
	}
	return classifyInbound(t.log, messageID, "", "", xmlBody)
}

// SendAck is a no-op: the Messenger handles the AS4 receipts itself.
func (t *PontonTransport) SendAck(_ context.Context, originalMsgID, _, _ string) error {
	t.log.Debug("SendAck called on PontonTransport (no-op)", "ref", originalMsgID)
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
