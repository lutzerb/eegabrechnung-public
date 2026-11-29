package serviceapi

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lutzerb/eegabrechnung/internal/mailutil"
	"github.com/lutzerb/eegabrechnung/internal/validate"
)

// Wertebereiche (Teil des Vertrags).
var (
	businessRoles = []string{"privat", "kleinunternehmer", "verein", "landwirt_pauschaliert", "unternehmen", "gemeinde_bga", "gemeinde_hoheitlich"}
	memberStatus  = []string{"ACTIVE", "INACTIVE"}
	directions    = []string{"CONSUMPTION", "GENERATION"}
	genTypes      = []string{"PV", "Windkraft", "Wasserkraft", "Biomasse", "Sonstige"}
	zaehlpunktRe  = regexp.MustCompile(`^AT[0-9]{31}$`)
)

const maxBulkMembers = 500

// MeterPointUpsert ist ein Zählpunkt innerhalb eines Mitglieds-Datensatzes.
// strasse/plz/ort/notizen/umspannwerk/anlagenname: fehlend = unverändert, "" = leeren.
type MeterPointUpsert struct {
	Zaehlpunkt      string  `json:"zaehlpunkt"`
	Energierichtung string  `json:"energierichtung"`
	Erzeugungsart   *string `json:"erzeugungsart,omitempty"`
	RegistriertSeit string  `json:"registriert_seit"`
	AbgemeldetAm    *string `json:"abgemeldet_am,omitempty"`
	Strasse         *string `json:"strasse,omitempty"`
	Plz             *string `json:"plz,omitempty"`
	Ort             *string `json:"ort,omitempty"`
	Notizen         *string `json:"notizen,omitempty"`
	Umspannwerk     *string `json:"umspannwerk,omitempty"`
	Anlagenname     *string `json:"anlagenname,omitempty"`
}

// MandateProof ist der Nachweis eines SEPA-Mandats.
type MandateProof struct {
	UnterschriebenAm *time.Time `json:"unterschrieben_am,omitempty"`
	IP               string     `json:"ip,omitempty"`
	Text             string     `json:"text,omitempty"`
}

// MemberUpsert ist der vollständige Mitglieds-Datensatz (kein Delta). mitglieds_nr, kundenkonto und
// status: fehlend = bestehenden Wert behalten (beim Anlegen: automatisch vergeben bzw. ACTIVE).
type MemberUpsert struct {
	ExternalID          string             `json:"external_id"`
	MitgliedsNr         string             `json:"mitglieds_nr,omitempty"`
	Kundenkonto         string             `json:"kundenkonto,omitempty"`
	Name1               string             `json:"name1"`
	Name2               string             `json:"name2,omitempty"`
	Email               string             `json:"email,omitempty"`
	Strasse             string             `json:"strasse,omitempty"`
	Plz                 string             `json:"plz,omitempty"`
	Ort                 string             `json:"ort,omitempty"`
	IBAN                string             `json:"iban,omitempty"`
	BusinessRole        string             `json:"business_role,omitempty"`
	UidNummer           string             `json:"uid_nummer,omitempty"`
	Status              string             `json:"status,omitempty"`
	BeitrittDatum       string             `json:"beitritt_datum,omitempty"`
	AustrittDatum       string             `json:"austritt_datum,omitempty"`
	TarifplanExternalID *string            `json:"tarifplan_external_id"`
	SepaMandat          *MandateProof      `json:"sepa_mandat,omitempty"`
	// titel/telefon/kontoinhaber/bankname: fehlend = unverändert, "" = leeren (anders als die
	// übrigen Felder, damit Partner, die sie nicht kennen, im Admin-UI gepflegte Werte nicht löschen).
	Titel        *string            `json:"titel,omitempty"`
	Telefon      *string            `json:"telefon,omitempty"`
	Kontoinhaber *string            `json:"kontoinhaber,omitempty"`
	Bankname     *string            `json:"bankname,omitempty"`
	Zaehlpunkte  []MeterPointUpsert `json:"zaehlpunkte,omitempty"`
}

// parsedMember ist ein geprüfter, normalisierter Eingabe-Datensatz.
type parsedMember struct {
	MemberUpsert
	beitritt, austritt *time.Time
	mpDates            []parsedMP
}

type parsedMP struct {
	MeterPointUpsert
	registriert time.Time
	abgemeldet  *time.Time
}

func parseDate(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func clean(s string) string { return mailutil.SanitizeHeaderValue(strings.TrimSpace(s)) }

func cleanPtr(p *string) *string {
	if p == nil {
		return nil
	}
	c := clean(*p)
	return &c
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// NormalizeIBAN entfernt Leerzeichen und vereinheitlicht auf Großbuchstaben.
func NormalizeIBAN(s string) string { return strings.ToUpper(strings.ReplaceAll(s, " ", "")) }

// validateMember prüft und normalisiert einen Mitglieds-Datensatz. Feldfehler tragen den Pfad
// (members[3].iban); prefix ist "" für Einzelaufrufe bzw. "members[i]." im Bulk.
func validateMember(in MemberUpsert, prefix string) (*parsedMember, []FieldError) {
	var errs []FieldError
	add := func(field, msg string) { errs = append(errs, FieldError{Field: prefix + field, Message: msg}) }

	p := &parsedMember{MemberUpsert: in}
	p.ExternalID = strings.TrimSpace(in.ExternalID)
	if p.ExternalID == "" || len(p.ExternalID) > 100 || hasControl(p.ExternalID) {
		add("external_id", "erforderlich, 1–100 Zeichen, keine Steuerzeichen")
	}
	p.Name1, p.Name2 = clean(in.Name1), clean(in.Name2)
	if p.Name1 == "" {
		add("name1", "erforderlich")
	}
	if len(p.Name1) > 200 || len(p.Name2) > 200 {
		add("name1", "höchstens 200 Zeichen")
	}
	p.Titel, p.Telefon, p.Kontoinhaber, p.Bankname = cleanPtr(in.Titel), cleanPtr(in.Telefon), cleanPtr(in.Kontoinhaber), cleanPtr(in.Bankname)
	limit := func(field string, v *string, max int) {
		if v != nil && utf8.RuneCountInString(*v) > max {
			add(field, fmt.Sprintf("höchstens %d Zeichen", max))
		}
	}
	limit("kontoinhaber", p.Kontoinhaber, 70) // SEPA Max70Text
	limit("titel", p.Titel, 100)
	limit("telefon", p.Telefon, 100)
	limit("bankname", p.Bankname, 100)
	p.Email = clean(in.Email)
	if p.Email != "" {
		if a, err := mail.ParseAddress(p.Email); err != nil || a.Address != p.Email {
			add("email", "keine gültige E-Mail-Adresse")
		}
	}
	p.Strasse, p.Plz, p.Ort = clean(in.Strasse), clean(in.Plz), clean(in.Ort)
	p.MitgliedsNr = clean(in.MitgliedsNr)
	p.Kundenkonto = clean(in.Kundenkonto)
	p.UidNummer = strings.ToUpper(strings.ReplaceAll(clean(in.UidNummer), " ", ""))
	if len(p.UidNummer) > 20 {
		add("uid_nummer", "höchstens 20 Zeichen")
	}
	if in.IBAN != "" {
		p.IBAN = NormalizeIBAN(in.IBAN)
		if !validate.IBAN(p.IBAN) {
			add("iban", "ungültige IBAN (AT/DE, Prüfsumme)")
		}
	}
	if in.BusinessRole != "" && !oneOf(in.BusinessRole, businessRoles) {
		add("business_role", "erlaubt: "+strings.Join(businessRoles, ", "))
	}
	if in.Status != "" && !oneOf(in.Status, memberStatus) {
		add("status", "erlaubt: ACTIVE, INACTIVE")
	}
	var err error
	if p.beitritt, err = parseDate(in.BeitrittDatum); err != nil {
		add("beitritt_datum", "Format YYYY-MM-DD")
	}
	if p.austritt, err = parseDate(in.AustrittDatum); err != nil {
		add("austritt_datum", "Format YYYY-MM-DD")
	}
	if p.beitritt != nil && p.austritt != nil && p.austritt.Before(*p.beitritt) {
		add("austritt_datum", "liegt vor beitritt_datum")
	}
	if in.SepaMandat != nil {
		if in.SepaMandat.UnterschriebenAm == nil {
			add("sepa_mandat.unterschrieben_am", "erforderlich, wenn sepa_mandat angegeben ist")
		}
		in.SepaMandat.IP = clean(in.SepaMandat.IP)
		in.SepaMandat.Text = strings.TrimSpace(in.SepaMandat.Text)
		p.SepaMandat = in.SepaMandat
	}

	seen := map[string]bool{}
	for i, z := range in.Zaehlpunkte {
		zp := fmt.Sprintf("zaehlpunkte[%d].", i)
		zadd := func(field, msg string) { add(zp+field, msg) }
		pm := parsedMP{MeterPointUpsert: z}
		pm.Zaehlpunkt = strings.ToUpper(strings.TrimSpace(z.Zaehlpunkt))
		if !zaehlpunktRe.MatchString(pm.Zaehlpunkt) {
			zadd("zaehlpunkt", "erwartet AT + 31 Ziffern (33 Zeichen)")
		} else if seen[pm.Zaehlpunkt] {
			zadd("zaehlpunkt", "im Datensatz doppelt")
		}
		seen[pm.Zaehlpunkt] = true
		if !oneOf(z.Energierichtung, directions) {
			zadd("energierichtung", "erlaubt: CONSUMPTION, GENERATION")
		}
		if z.Erzeugungsart != nil && *z.Erzeugungsart != "" {
			if z.Energierichtung != "GENERATION" {
				zadd("erzeugungsart", "nur bei energierichtung GENERATION")
			} else if !oneOf(*z.Erzeugungsart, genTypes) {
				zadd("erzeugungsart", "erlaubt: "+strings.Join(genTypes, ", "))
			}
		}
		if z.RegistriertSeit == "" {
			zadd("registriert_seit", "erforderlich — ohne Datum werden Messwerte nicht zugeordnet")
		} else if t, err := parseDate(z.RegistriertSeit); err != nil {
			zadd("registriert_seit", "Format YYYY-MM-DD")
		} else {
			pm.registriert = *t
		}
		if z.AbgemeldetAm != nil && *z.AbgemeldetAm != "" {
			t, err := parseDate(*z.AbgemeldetAm)
			switch {
			case err != nil:
				zadd("abgemeldet_am", "Format YYYY-MM-DD")
			case !pm.registriert.IsZero() && t.Before(pm.registriert):
				zadd("abgemeldet_am", "liegt vor registriert_seit")
			default:
				pm.abgemeldet = t
			}
		}
		pm.Strasse, pm.Plz, pm.Ort, pm.Notizen = cleanPtr(z.Strasse), cleanPtr(z.Plz), cleanPtr(z.Ort), cleanPtr(z.Notizen)
		pm.Umspannwerk, pm.Anlagenname = cleanPtr(z.Umspannwerk), cleanPtr(z.Anlagenname)
		if pm.Umspannwerk != nil && utf8.RuneCountInString(*pm.Umspannwerk) > 100 {
			zadd("umspannwerk", "höchstens 100 Zeichen")
		}
		if pm.Anlagenname != nil && utf8.RuneCountInString(*pm.Anlagenname) > 60 {
			zadd("anlagenname", "höchstens 60 Zeichen")
		}
		p.mpDates = append(p.mpDates, pm)
	}
	return p, errs
}
