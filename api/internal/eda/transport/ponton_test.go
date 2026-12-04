package transport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/eda/types"
)

var testLog = slog.New(slog.NewTextHandler(io.Discard, nil))

const cpDocXML = `<?xml version="1.0" encoding="UTF-8"?>
<cp:CPDocument xmlns:cp="http://www.ebutilities.at/schemata/customerprocesses/cpdocument/01p10" xmlns:ct="http://www.ebutilities.at/schemata/customerprocesses/common/types/01p20">
<cp:MarketParticipantDirectory><ct:RoutingHeader><ct:Sender><ct:MessageAddress>AT008000</ct:MessageAddress></ct:Sender><ct:Receiver><ct:MessageAddress>RC105970</ct:MessageAddress></ct:Receiver></ct:RoutingHeader><cp:DocumentMode>PROD</cp:DocumentMode><cp:MessageCode>ABLEHNUNG_CCMS</cp:MessageCode></cp:MarketParticipantDirectory>
</cp:CPDocument>`

// fakeAdapter mimics the documented behaviour of the PONTON X/P Http Adapter.
type fakeAdapter struct {
	mu        sync.Mutex
	user, pw  string
	queue     []fakeDoc // pending inbound documents
	outbound  []*http.Request
	outBodies []string
	status    int // status for outbound; 0 = 204
	lastIDs   []string
}

type fakeDoc struct{ id, msgID, body string }

func (f *fakeAdapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, p, ok := r.BasicAuth()
	if !ok || u != f.user || p != f.pw {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/httpadapter/outbound":
		b, _ := io.ReadAll(r.Body)
		f.outbound = append(f.outbound, r.Clone(context.Background()))
		f.outBodies = append(f.outBodies, string(b))
		if f.status != 0 {
			w.WriteHeader(f.status)
			_, _ = w.Write([]byte("schema validation failed"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == "/httpadapter/inbound":
		last := r.Header.Get("X-LastId")
		f.lastIDs = append(f.lastIDs, last)
		if last != "" && r.Header.Get("X-DeleteAfterConfirmation") == "true" {
			// confirm: drop the delivered head of the queue
			if len(f.queue) > 0 && f.queue[0].id == last {
				f.queue = f.queue[1:]
			}
		}
		if len(f.queue) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		d := f.queue[0]
		w.Header().Set("X-Id", d.id)
		w.Header().Set("X-MessageId", d.msgID)
		_, _ = w.Write([]byte(d.body))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTestPonton(t *testing.T, f *fakeAdapter, mut func(*PontonConfig)) *PontonTransport {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := PontonConfig{BaseURL: srv.URL + "/httpadapter", Username: f.user, Password: f.pw}
	if mut != nil {
		mut(&cfg)
	}
	tr, err := NewPontonTransport(cfg, testLog)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestPontonSend(t *testing.T) {
	f := &fakeAdapter{user: "eda", pw: "secret"}
	tr := newTestPonton(t, f, nil)
	id := uuid.NewString()
	msg := &types.Message{ID: id, Process: "CM_REV_SP", From: "rc105970@edanet.at", To: "AT008000", XMLPayload: "<x/>"}
	if err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	r := f.outbound[0]
	if got := r.Header.Get("X-BackendSenderId"); got != "RC105970" {
		t.Errorf("sender = %q", got)
	}
	if got := r.Header.Get("X-BackendReceiverId"); got != "AT008000" {
		t.Errorf("receiver = %q", got)
	}
	if got := r.Header.Get("X-MessageId"); got != id {
		t.Errorf("message id = %q, want %q", got, id)
	}
	if r.Header.Get("X-MessageType") != "" {
		t.Error("type headers must be off by default")
	}
	if f.outBodies[0] != "<x/>" {
		t.Errorf("body = %q", f.outBodies[0])
	}
	if !strings.HasPrefix(msg.Subject, "[CM_REV_SP_01.") || !strings.Contains(msg.Subject, id) {
		t.Errorf("subject = %q", msg.Subject)
	}
}

func TestPontonSendTypeHeaders(t *testing.T) {
	f := &fakeAdapter{user: "eda", pw: "secret"}
	tr := newTestPonton(t, f, func(c *PontonConfig) { c.SendTypeHeaders = true })
	msg := &types.Message{ID: uuid.NewString(), Process: "EC_REQ_ONL", From: "RC1", To: "AT2", XMLPayload: "<x/>"}
	if err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	r := f.outbound[0]
	if r.Header.Get("X-MessageType") != "EC_REQ_ONL" || !strings.Contains(r.Header.Get("X-MessageVersion"), ".") {
		t.Errorf("type headers: %q / %q", r.Header.Get("X-MessageType"), r.Header.Get("X-MessageVersion"))
	}
}

func TestPontonSendErrors(t *testing.T) {
	f := &fakeAdapter{user: "eda", pw: "secret", status: http.StatusBadRequest}
	tr := newTestPonton(t, f, nil)
	err := tr.Send(context.Background(), &types.Message{ID: uuid.NewString(), Process: "CM_REV_SP", From: "RC1", To: "AT2", XMLPayload: "<x/>"})
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "schema validation failed") {
		t.Errorf("want 400 error with body, got %v", err)
	}

	if err := tr.Send(context.Background(), &types.Message{Process: "CM_REV_SP", From: "", To: "AT2"}); err == nil {
		t.Error("missing sender must fail before any request")
	}

	bad := newTestPonton(t, f, func(c *PontonConfig) { c.Password = "wrong" })
	err = bad.Send(context.Background(), &types.Message{ID: uuid.NewString(), Process: "CM_REV_SP", From: "RC1", To: "AT2", XMLPayload: "<x/>"})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("want 401 error, got %v", err)
	}
}

func TestPontonPollConfirmsOnNextPoll(t *testing.T) {
	f := &fakeAdapter{user: "eda", pw: "secret", queue: []fakeDoc{
		{id: "11", msgID: "m-1", body: cpDocXML},
		{id: "12", msgID: "m-2", body: "<not-eda-xml/>"},
	}}
	tr := newTestPonton(t, f, nil)

	msgs, err := tr.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	if msgs[0].Process != "CPDocument" || msgs[0].ID != "m-1" || msgs[0].From != "AT008000" || msgs[0].To != "RC105970" {
		t.Errorf("first message = %+v", msgs[0])
	}
	if msgs[1].Process != types.ProcessParseError {
		t.Errorf("unparseable document must become a parse error, got %q", msgs[1].Process)
	}
	// 3 requests: (no lastId) → 11, (lastId 11) → 12, (lastId 12) → 404 and queue drained.
	if len(f.lastIDs) != 3 || f.lastIDs[0] != "" || f.lastIDs[1] != "11" || f.lastIDs[2] != "12" {
		t.Errorf("X-LastId sequence = %q", f.lastIDs)
	}
	if len(f.queue) != 0 {
		t.Errorf("queue should be drained, has %d", len(f.queue))
	}

	// Nothing new: next poll is empty.
	msgs, err = tr.Poll(context.Background())
	if err != nil || len(msgs) != 0 {
		t.Fatalf("empty poll: %v %v", msgs, err)
	}
}

func TestPontonPollRedeliversWhenNotConfirmed(t *testing.T) {
	// Messenger restarts / our process restarts: pendingConfirm is lost, the
	// document is delivered again with the same MessageId (worker dedups on it).
	f := &fakeAdapter{user: "eda", pw: "secret", queue: []fakeDoc{{id: "5", msgID: "m-5", body: cpDocXML}}}
	tr := newTestPonton(t, f, func(c *PontonConfig) { c.MaxPerPoll = 1 })
	first, err := tr.Poll(context.Background())
	if err != nil || len(first) != 1 {
		t.Fatalf("first poll: %v %v", first, err)
	}
	fresh := newTestPonton(t, f, nil) // new process, no pendingConfirm
	again, err := fresh.Poll(context.Background())
	if err != nil || len(again) != 1 || again[0].ID != "m-5" {
		t.Fatalf("redelivery: %v %v", again, err)
	}
}

func TestPontonPollAuthError(t *testing.T) {
	f := &fakeAdapter{user: "eda", pw: "secret"}
	tr := newTestPonton(t, f, func(c *PontonConfig) { c.Username = "nobody" })
	if _, err := tr.Poll(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("want 401 error, got %v", err)
	}
}

func TestNewPontonTransportValidatesURL(t *testing.T) {
	for _, u := range []string{"", "ponton-xp:8081", "ftp://x/y"} {
		if _, err := NewPontonTransport(PontonConfig{BaseURL: u}, testLog); err == nil {
			t.Errorf("BaseURL %q should be rejected", u)
		}
	}
}

func TestSplitProzessID(t *testing.T) {
	for in, want := range map[string][2]string{
		"CM_REV_SP_01.30":         {"CM_REV_SP", "01.30"},
		"EC_PRTFACT_CHANGE_01.10": {"EC_PRTFACT_CHANGE", "01.10"},
		"NOVERSION":               {"NOVERSION", ""},
	} {
		if typ, ver := splitProzessID(in); typ != want[0] || ver != want[1] {
			t.Errorf("splitProzessID(%q) = %q,%q", in, typ, ver)
		}
	}
}
