package handler

// Now-Cast-Freigabe (Datenvertrag mit einem Now-Cast-Dienst, Teil 2): die EEG gibt
// ihre Summenwerte frei und nimmt, wenn sie die Mindestgröße nicht erfüllt, den
// AV-Vertrag an. Übermittelt wird in diesem Teil noch nichts.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/nowcast"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// nowcastTextStatus ist ein annehmbarer Text samt laufender Annahme.
type nowcastTextStatus struct {
	Text    nowcast.Text            `json:"text"`
	Laufend *domain.NowcastFreigabe `json:"laufend"` // laufende Annahme, auch in älterer Fassung
	Aktuell bool                    `json:"aktuell"` // laufende Annahme ist die aktuelle Fassung
}

type nowcastFreigabeResponse struct {
	Mindestgroesse       domain.Mindestgroesse    `json:"mindestgroesse"`
	StandortGesetzt      bool                     `json:"standort_gesetzt"`
	Freigabe             nowcastTextStatus        `json:"freigabe"`
	AVV                  nowcastTextStatus        `json:"avv"`
	AVVErforderlich      bool                     `json:"avv_erforderlich"`
	UebermittlungErlaubt bool                     `json:"uebermittlung_erlaubt"`
	Historie             []domain.NowcastFreigabe `json:"historie"`
}

// GetNowcastFreigabe handles GET /api/v1/eegs/{eegID}/nowcast/freigabe
func (h *EEGHandler) GetNowcastFreigabe(w http.ResponseWriter, r *http.Request) {
	_, eeg, ok := requireEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	h.writeNowcastFreigabe(w, r, eeg.ID)
}

type nowcastAnnahmeRequest struct {
	Art                     string `json:"art"`
	Fassung                 string `json:"fassung"`
	Pruefsumme              string `json:"pruefsumme"`
	Name                    string `json:"name"`
	Funktion                string `json:"funktion"`
	VertretungBestaetigt    bool   `json:"vertretung_bestaetigt"`
	VerantwortungBestaetigt bool   `json:"verantwortung_bestaetigt"`
}

// PostNowcastFreigabe handles POST /api/v1/eegs/{eegID}/nowcast/freigabe — nimmt
// die Freigabe oder den AV-Vertrag in der aktuellen Fassung an. Nur Admins.
func (h *EEGHandler) PostNowcastFreigabe(w http.ResponseWriter, r *http.Request) {
	claims, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	var req nowcastAnnahmeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	text, err := nowcast.Aktuell(req.Art)
	if err != nil {
		jsonError(w, "art muss freigabe oder avv sein", http.StatusBadRequest)
		return
	}
	if req.Fassung != text.Fassung || req.Pruefsumme != text.Pruefsumme {
		jsonError(w, "Der Text wurde inzwischen geändert. Bitte die Seite neu laden und die aktuelle Fassung lesen.", http.StatusConflict)
		return
	}
	name, funktion := strings.TrimSpace(req.Name), strings.TrimSpace(req.Funktion)
	if name == "" || funktion == "" || utf8.RuneCountInString(name) > 200 || utf8.RuneCountInString(funktion) > 200 {
		jsonError(w, "Name und Funktion angeben (je höchstens 200 Zeichen).", http.StatusBadRequest)
		return
	}
	if !req.VertretungBestaetigt {
		jsonError(w, "Bitte bestätigen, dass Sie die Energiegemeinschaft vertreten dürfen.", http.StatusBadRequest)
		return
	}
	if req.Art == nowcast.ArtFreigabe && !req.VerantwortungBestaetigt {
		jsonError(w, "Bitte bestätigen, dass die Energiegemeinschaft für die Weitergabe der Daten verantwortlich ist.", http.StatusBadRequest)
		return
	}
	if req.Art == nowcast.ArtAVV {
		alle, err := h.eegRepo.NowcastFreigaben(r.Context(), eeg.ID)
		if err != nil {
			jsonError(w, "query error", http.StatusInternalServerError)
			return
		}
		if domain.LaufendeFreigabe(alle, nowcast.ArtFreigabe) == nil {
			jsonError(w, "Bitte zuerst die Freigabe erteilen.", http.StatusConflict)
			return
		}
	}
	f := domain.NowcastFreigabe{
		Art:                req.Art,
		Fassung:            text.Fassung,
		Pruefsumme:         text.Pruefsumme,
		EEGBezeichnung:     eegBezeichnung(eeg),
		AngenommenVon:      claimsUserID(claims.Subject),
		AngenommenName:     name,
		AngenommenFunktion: funktion,
	}
	if err := h.eegRepo.NowcastFreigabeAnnehmen(r.Context(), eeg.ID, f); err != nil {
		if errors.Is(err, repository.ErrFreigabeLaeuftBereits) {
			jsonError(w, "Gleichzeitig wurde eine andere Annahme gespeichert. Bitte die Seite neu laden.", http.StatusConflict)
			return
		}
		jsonError(w, "failed to save", http.StatusInternalServerError)
		return
	}
	h.writeNowcastFreigabe(w, r, eeg.ID)
}

// DeleteNowcastFreigabe handles DELETE /api/v1/eegs/{eegID}/nowcast/freigabe —
// widerruft Freigabe und AV-Vertrag. Nur Admins.
func (h *EEGHandler) DeleteNowcastFreigabe(w http.ResponseWriter, r *http.Request) {
	claims, eeg, ok := requireAdminEEGAccess(w, r, h.eegRepo)
	if !ok {
		return
	}
	von := claimsUserID(claims.Subject)
	name := ""
	if von != nil {
		name = h.eegRepo.UserName(r.Context(), *von)
	}
	if _, err := h.eegRepo.NowcastFreigabeWiderrufen(r.Context(), eeg.ID, von, name); err != nil {
		jsonError(w, "failed to save", http.StatusInternalServerError)
		return
	}
	h.writeNowcastFreigabe(w, r, eeg.ID)
}

func (h *EEGHandler) writeNowcastFreigabe(w http.ResponseWriter, r *http.Request, eegID uuid.UUID) {
	ctx := r.Context()
	alle, err := h.eegRepo.NowcastFreigaben(ctx, eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	standort, err := h.eegRepo.NowcastStandort(ctx, eegID)
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	bis := viennaToday() // ausschließlich: heute ist noch nicht vollständig
	von := bis.AddDate(0, 0, -domain.MindestgroesseTage)
	bezug, einspeisung, err := h.eegRepo.NowcastEnergieJeMitglied(ctx, eegID, viennaMidnight(von), viennaMidnight(bis))
	if err != nil {
		jsonError(w, "query error", http.StatusInternalServerError)
		return
	}
	resp := nowcastFreigabeResponse{
		Mindestgroesse:  domain.PruefeMindestgroesse(von, bis.AddDate(0, 0, -1), bezug, einspeisung),
		StandortGesetzt: standort.Lat != nil && standort.Lon != nil,
		Historie:        alle,
	}
	for _, art := range nowcast.Arten {
		text, err := nowcast.Aktuell(art)
		if err != nil {
			jsonError(w, "text error", http.StatusInternalServerError)
			return
		}
		st := nowcastTextStatus{Text: text, Laufend: domain.LaufendeFreigabe(alle, art)}
		st.Aktuell = st.Laufend != nil && st.Laufend.Fassung == text.Fassung && st.Laufend.Pruefsumme == text.Pruefsumme
		if art == nowcast.ArtFreigabe {
			resp.Freigabe = st
		} else {
			resp.AVV = st
		}
	}
	resp.AVVErforderlich = !resp.Mindestgroesse.Erfuellt
	resp.UebermittlungErlaubt = domain.UebermittlungErlaubt(resp.Freigabe.Aktuell, resp.AVV.Aktuell,
		resp.Mindestgroesse.Erfuellt, resp.StandortGesetzt)
	jsonOK(w, resp)
}

// eegBezeichnung hält fest, für welche EEG angenommen wurde (Name und Anschrift).
func eegBezeichnung(eeg *domain.EEG) string {
	parts := []string{eeg.Name}
	ort := strings.TrimSpace(strings.TrimSpace(eeg.Plz) + " " + strings.TrimSpace(eeg.Ort))
	for _, p := range []string{strings.TrimSpace(eeg.Strasse), ort} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

func claimsUserID(subject string) *uuid.UUID {
	id, err := uuid.Parse(subject)
	if err != nil {
		return nil
	}
	return &id
}

// viennaMidnight ist der Beginn des Wiener Kalendertags d (d als UTC-Mitternacht).
func viennaMidnight(d time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		return d
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}
