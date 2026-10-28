package xml

import (
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

// CMRevokeDoc holds the parsed fields from an inbound CMRevoke message.
// MessageCode distinguishes the two inbound variants:
//   - "AUFHEBUNG_CCMS"     → CM_REV_CUS: customer revoked their own consent
//   - "AUFHEBUNG_CCMS_IMP" → CM_REV_IMP: Netzbetreiber revokes due to impossibility
type CMRevokeDoc struct {
	MessageCode    string // "AUFHEBUNG_CCMS", "AUFHEBUNG_CCMS_IMP", or "AUFHEBUNG_CCMI"
	From           string // Sender Marktpartner-ID (Netzbetreiber)
	To             string // Receiver Marktpartner-ID (EEG)
	ConversationID string // ct:ConversationId
	MeteringPoint  string // cp:MeteringPoint
	ConsentID      string // cp:ConsentId
	ConsentEnd     string // cp:ConsentEnd (date string YYYY-MM-DD)
	ReasonKey      int    // cp:ReasonKey
	Reason         string // cp:Reason — free-text reason from the Netzbetreiber
}

// ReasonText returns a human-readable description of why the Netzbetreiber revoked consent,
// per the ebutilities.at CMRevoke fixed ReasonKey values (1-3), falling back to the free-text
// Reason field for ReasonKey 0 ("other reason, see Reason") or an unrecognized key.
func (d *CMRevokeDoc) ReasonText() string {
	switch d.ReasonKey {
	case 1:
		return "Kunde ist nicht mehr Vertragspartner"
	case 2:
		return "Geforderte Granularität ist nicht mehr verfügbar"
	case 3:
		return "Neuer FSP (Flexibility Service Provider)"
	}
	if d.Reason != "" {
		return d.Reason
	}
	return "(kein Grund angegeben)"
}

// ConsentEndDate parses ConsentEnd as a calendar day (midnight UTC). Wiener Netze send the
// field as xs:date with a time-zone suffix ("2026-09-30+02:00"), other Netzbetreiber without
// one ("2026-09-30") — a plain time.Parse("2006-01-02") rejects the first form, which used
// to abort the whole revoke handling before abgemeldet_am was set or the operator was told.
// ok is false when the field is empty or not a date.
func (d *CMRevokeDoc) ConsentEndDate() (t time.Time, ok bool) {
	if strings.TrimSpace(d.ConsentEnd) == "" {
		return time.Time{}, false
	}
	t, err := parseCRDateOnly(strings.TrimSpace(d.ConsentEnd))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// IsCMRevoke returns true if xmlStr looks like a CMRevoke document.
func IsCMRevoke(xmlStr string) bool {
	return strings.Contains(xmlStr, "cmrevoke") ||
		strings.Contains(xmlStr, "AUFHEBUNG_CCMS") ||
		strings.Contains(xmlStr, "CMRevoke")
}

// ParseCMRevoke parses an inbound CMRevoke XML (CM_REV_CUS or CM_REV_IMP from Netzbetreiber).
func ParseCMRevoke(xmlStr string) (*CMRevokeDoc, error) {
	var doc xmlCMRevokeRoot
	if err := xml.Unmarshal([]byte(xmlStr), &doc); err != nil {
		return nil, fmt.Errorf("xml.Unmarshal CMRevoke: %w", err)
	}
	return &CMRevokeDoc{
		MessageCode:    doc.MarketDir.MessageCode,
		From:           doc.MarketDir.RoutingHeader.Sender.MessageAddress,
		To:             doc.MarketDir.RoutingHeader.Receiver.MessageAddress,
		ConversationID: doc.ProcessDir.ConversationID,
		MeteringPoint:  doc.ProcessDir.MeteringPoint,
		ConsentID:      doc.ProcessDir.ConsentID,
		ConsentEnd:     doc.ProcessDir.ConsentEnd,
		ReasonKey:      doc.ProcessDir.ReasonKey,
		Reason:         doc.ProcessDir.Reason,
	}, nil
}

// ── XML unmarshal structs (local-name matching) ──────────────────────────────

type xmlCMRevokeRoot struct {
	XMLName    xml.Name              `xml:"CMRevoke"`
	MarketDir  xmlCMRevokeMarketDir  `xml:"MarketParticipantDirectory"`
	ProcessDir xmlCMRevokeProcessDir `xml:"ProcessDirectory"`
}

type xmlCMRevokeMarketDir struct {
	DocumentMode  string                `xml:"DocumentMode,attr"`
	MessageCode   string                `xml:"MessageCode"`
	RoutingHeader xmlCMRevokeRouting    `xml:"RoutingHeader"`
}

type xmlCMRevokeRouting struct {
	Sender   struct {
		MessageAddress string `xml:"MessageAddress"`
	} `xml:"Sender"`
	Receiver struct {
		MessageAddress string `xml:"MessageAddress"`
	} `xml:"Receiver"`
}

type xmlCMRevokeProcessDir struct {
	MessageID      string `xml:"MessageId"`
	ConversationID string `xml:"ConversationId"`
	MeteringPoint  string `xml:"MeteringPoint"`
	ConsentID      string `xml:"ConsentId"`
	ConsentEnd     string `xml:"ConsentEnd"`
	ReasonKey      int    `xml:"ReasonKey"`
	Reason         string `xml:"Reason"`
}
