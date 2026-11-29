package serviceapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

func itoa(i int) string { return strconv.Itoa(i) }

type syncCounter struct {
	Count    int    `json:"count"`
	Checksum string `json:"checksum"`
}

func fmtDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

func checksum(lines []string) string {
	sort.Strings(lines)
	h := sha256.New()
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// computeSyncState liefert Zähler/Prüfsummen der über die Service-API verwalteten Stammdaten
// (Mitglieder mit external_id samt Zählpunkten, Tarifpläne mit external_id) und Hinweise auf Lücken.
func (d *Deps) computeSyncState(r *http.Request, eegID uuid.UUID) (map[string]any, error) {
	ctx := r.Context()
	members, err := d.Master.Members.ListByEeg(ctx, eegID)
	if err != nil {
		return nil, err
	}
	vc, err := d.loadViewContext(ctx, eegID)
	if err != nil {
		return nil, err
	}
	var mLines, pLines, tLines []string
	warnings := []Warning{}
	for _, m := range members {
		ext, managed := vc.extIDs[m.ID]
		mps := vc.mps[m.ID]
		ref := ext
		if !managed {
			ref = m.MitgliedsNr
			warnings = append(warnings, Warning{Code: "member_without_external_id", Ref: ref,
				Message: "Mitglied wird nicht über die Service-API verwaltet (keine external_id)"})
			continue
		}
		tariffExt := ""
		if m.TariffScheduleID != nil {
			tariffExt = vc.tariffExt[*m.TariffScheduleID]
		}
		mLines = append(mLines, strings.Join([]string{ext, m.MitgliedsNr, m.Kundenkonto, m.Name1, m.Name2, m.Email, m.Strasse, m.Plz, m.Ort,
			m.Titel, m.Telefon, m.Kontoinhaber, m.Bankname,
			NormalizeIBAN(m.IBAN), m.BusinessRole, m.UidNummer, m.Status, fmtDate(m.BeitrittsDatum), fmtDate(m.AustrittsDatum), tariffExt}, "|"))
		activeMP := 0
		for _, mp := range mps {
			pLines = append(pLines, strings.Join([]string{ext, mp.Zaehlpunkt, mp.Energierichtung, ptrStr(mp.GenerationType),
				fmtDate(mp.RegistriertSeit), fmtDate(mp.AbgemeldetAm), mp.Strasse, mp.Plz, mp.Ort, mp.Notes, mp.Umspannwerk, mp.Anlagenname}, "|"))
			if mp.AbgemeldetAm == nil {
				activeMP++
				if mp.RegistriertSeit == nil {
					warnings = append(warnings, Warning{Code: "zaehlpunkt_no_registration", Ref: mp.Zaehlpunkt,
						Message: "Zählpunkt ohne registriert_seit — Messwerte werden nicht zugeordnet"})
				}
			}
		}
		if m.Status == "ACTIVE" {
			if m.IBAN == "" {
				warnings = append(warnings, Warning{Code: "member_without_iban", Ref: ext, Message: "aktives Mitglied ohne IBAN (kein Lastschrifteinzug)"})
			}
			if m.Email == "" {
				warnings = append(warnings, Warning{Code: "member_without_email", Ref: ext, Message: "aktives Mitglied ohne E-Mail (kein Versand)"})
			}
			if activeMP == 0 {
				warnings = append(warnings, Warning{Code: "member_without_meter_point", Ref: ext, Message: "aktives Mitglied ohne aktiven Zählpunkt"})
			}
		}
	}
	for id, ext := range vc.tariffExt {
		tLines = append(tLines, ext+"|"+id.String())
	}
	sort.Slice(warnings, func(i, j int) bool {
		if warnings[i].Code != warnings[j].Code {
			return warnings[i].Code < warnings[j].Code
		}
		return warnings[i].Ref < warnings[j].Ref
	})
	mc, pc, tc := checksum(mLines), checksum(pLines), checksum(tLines)
	return map[string]any{
		"checksum":     checksum([]string{mc, pc, tc}),
		"members":      syncCounter{Count: len(mLines), Checksum: mc},
		"meter_points": syncCounter{Count: len(pLines), Checksum: pc},
		"tariff_plans": syncCounter{Count: len(tLines), Checksum: tc},
		"warnings":     warnings,
	}, nil
}

func (d *Deps) syncState(w http.ResponseWriter, r *http.Request) {
	eeg, ok := d.eegFromRequest(w, r)
	if !ok {
		return
	}
	st, err := d.computeSyncState(r, eeg.ID)
	if err != nil {
		WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "Interner Fehler", "")
		return
	}
	writeJSON(w, http.StatusOK, st)
}
