package transport

import (
	"log/slog"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/eda/types"
	edaxml "github.com/lutzerb/eegabrechnung/internal/eda/xml"
)

// classifyInbound turns the raw XML of an inbound EDA document into a
// types.Message with the process type the worker routes on. It is shared by all
// transports (MAIL, PONTON) so that a document is interpreted identically no
// matter how it arrived.
//
// subject and emailBody only exist for the MAIL transport (edanet Subject line
// and the plain-text part); other transports pass "". A document that cannot be
// parsed yields a message with Process == types.ProcessParseError (the worker
// stores it in eda_errors) — the function never returns nil.
func classifyInbound(log *slog.Logger, messageID, subject, emailBody, xmlBody string) *types.Message {
	parseError := func() *types.Message {
		return &types.Message{
			ID:         messageID,
			Process:    types.ProcessParseError,
			Direction:  types.DirectionInbound,
			Subject:    subject,
			EmailBody:  emailBody,
			XMLPayload: xmlBody,
			CreatedAt:  time.Now().UTC(),
		}
	}
	base := func(process string) *types.Message {
		return &types.Message{
			ID:         messageID,
			Process:    process,
			Direction:  types.DirectionInbound,
			Subject:    subject,
			EmailBody:  emailBody,
			XMLPayload: xmlBody,
			CreatedAt:  time.Now().UTC(),
		}
	}

	switch {
	case edaxml.IsCRMsg(xmlBody):
		record, err := edaxml.ParseCRMsg(xmlBody)
		if err != nil {
			log.Warn("failed to parse CR_MSG — storing as parse error", "message_id", messageID, "error", err)
			return parseError()
		}
		m := base(types.ProcessCRMsg)
		m.From = record.From
		m.To = record.To
		m.GemeinschaftID = record.GemeinschaftID
		return m

	case edaxml.IsCPNotification(xmlBody):
		// CPNotification = transport-level delivery confirmation.
		notif := edaxml.ParseCPNotification(xmlBody)
		m := base("ANTWORT_PT")
		m.From = notif.From
		m.To = notif.To
		return m

	case edaxml.IsCMNotification(xmlBody):
		// CMNotification = Netzbetreiber consent response (ZUSTIMMUNG_ECON / ABLEHNUNG_ECON).
		m := base("CMNotification")
		if r, err := edaxml.ParseCMNotification(xmlBody); err == nil {
			m.From = r.From
			m.To = r.To
		}
		return m

	case edaxml.IsECMPList(xmlBody):
		// ECMPList = Zählpunktliste response from Netzbetreiber.
		m := base("ECMPList")
		if r, err := edaxml.ParseECMPList(xmlBody); err == nil {
			m.From = r.From
			m.To = r.To
		}
		return m

	case edaxml.IsEDASendError(xmlBody):
		// EDASendError = gateway XML validation rejection.
		return base("EDASendError")

	case edaxml.IsCPDocument(xmlBody):
		// CPDocument = confirmation from the market platform.
		m := base("CPDocument")
		if r, err := edaxml.ParseCPDocument(xmlBody); err == nil {
			m.From = r.From
			m.To = r.To
		}
		return m

	case edaxml.IsCMRevoke(xmlBody):
		// CMRevoke = Netzbetreiber notifies us of consent revocation.
		// CM_REV_CUS (AUFHEBUNG_CCMS): customer revoked voluntarily.
		// CM_REV_IMP (AUFHEBUNG_CCMS_IMP / AUFHEBUNG_CCMI): Netzbetreiber revokes on
		// its own initiative (impossibility, or a Zählpunkt-Lieferantenwechsel
		// resetting third-party consents).
		m := base("CM_REV_CUS")
		if r, err := edaxml.ParseCMRevoke(xmlBody); err == nil {
			m.From = r.From
			m.To = r.To
			if r.MessageCode == "AUFHEBUNG_CCMS_IMP" || r.MessageCode == "AUFHEBUNG_CCMI" {
				m.Process = "CM_REV_IMP"
			}
		}
		return m
	}

	m, err := edaxml.ParseAnforderung(xmlBody)
	if err != nil {
		log.Warn("failed to parse EDA XML — storing as parse error", "message_id", messageID, "error", err)
		return parseError()
	}
	m.ID = messageID
	m.Subject = subject
	m.EmailBody = emailBody
	return m
}
