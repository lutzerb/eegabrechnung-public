// apikey verwaltet Service-API-Schlüssel (Erzeugen, Auflisten, Widerrufen).
//
// Aufruf im laufenden API-Container:
//
//	docker compose exec eegabrechnung-api ./apikey create -org <org-uuid> -name "Partner X" \
//	    -scopes master:read,master:write,readings:write,billing:run,billing:read,sepa:read
//	docker compose exec eegabrechnung-api ./apikey list -org <org-uuid>
//	docker compose exec eegabrechnung-api ./apikey revoke -org <org-uuid> -id <key-uuid>
//	docker compose exec eegabrechnung-api ./apikey usage -org <org-uuid> -id <key-uuid> [-from 2026-11] [-to 2026-12]
//
// Der Klartext-Schlüssel wird bei "create" genau einmal ausgegeben und ist danach nicht
// mehr abrufbar (gespeichert wird nur der SHA-256-Hash).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lutzerb/eegabrechnung/internal/db"
	"github.com/lutzerb/eegabrechnung/internal/repository"
	"github.com/lutzerb/eegabrechnung/internal/serviceapi"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://eegabrechnung:eegabrechnung@localhost:26433/eegabrechnung?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := db.ConnectNoMigrate(ctx, dsn)
	if err != nil {
		fail("Datenbank: %v", err)
	}
	defer pool.Close()
	repo := repository.NewAPIKeyRepository(pool)

	switch cmd {
	case "create":
		create(ctx, repo, args)
	case "list":
		list(ctx, repo, args)
	case "revoke":
		revoke(ctx, repo, args)
	case "usage":
		usageCmd(ctx, repository.NewServiceAuditRepository(pool), args)
	default:
		usage()
	}
}

func create(ctx context.Context, repo *repository.APIKeyRepository, args []string) {
	fs := flag.NewFlagSet("create", flag.ExitOnError)
	org := fs.String("org", "", "Organisations-UUID (Pflicht)")
	eeg := fs.String("eeg", "", "EEG-UUID (optional; ohne = alle EEGs der Organisation)")
	name := fs.String("name", "", "Bezeichnung des Schlüssels (Pflicht)")
	scopes := fs.String("scopes", "", "Scopes, kommagetrennt (Pflicht): "+strings.Join(serviceapi.AllScopes, ","))
	rate := fs.Int("rate", 600, "Aufrufe pro Minute")
	test := fs.Bool("test", false, "Sandbox-Schlüssel (sk_test_…) statt sk_live_…")
	expires := fs.String("expires", "", "Ablaufdatum YYYY-MM-DD (optional)")
	_ = fs.Parse(args)

	orgID, err := uuid.Parse(*org)
	if err != nil {
		fail("-org muss eine UUID sein")
	}
	if strings.TrimSpace(*name) == "" {
		fail("-name ist erforderlich")
	}
	var sc []string
	for _, s := range strings.Split(*scopes, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !serviceapi.ValidScope(s) {
			fail("unbekannter Scope %q", s)
		}
		sc = append(sc, s)
	}
	if len(sc) == 0 {
		fail("-scopes ist erforderlich")
	}
	k := &repository.APIKey{OrganizationID: orgID, Name: strings.TrimSpace(*name), Scopes: sc, RateLimitPerMin: *rate}
	if *eeg != "" {
		id, err := uuid.Parse(*eeg)
		if err != nil {
			fail("-eeg muss eine UUID sein")
		}
		k.EegID = &id
	}
	if *expires != "" {
		t, err := time.Parse("2006-01-02", *expires)
		if err != nil {
			fail("-expires muss YYYY-MM-DD sein")
		}
		k.ExpiresAt = &t
	}

	plain, prefix, hash, err := serviceapi.GenerateKey(!*test)
	if err != nil {
		fail("%v", err)
	}
	k.KeyPrefix = prefix
	if err := repo.Create(ctx, k, hash); err != nil {
		fail("speichern: %v", err)
	}
	fmt.Printf("Schlüssel-ID: %s\nName:         %s\nScopes:       %s\n\n", k.ID, k.Name, strings.Join(k.Scopes, ","))
	fmt.Printf("API-Schlüssel (wird nur jetzt angezeigt, sicher übergeben):\n\n    %s\n\n", plain)
}

func list(ctx context.Context, repo *repository.APIKeyRepository, args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	org := fs.String("org", "", "Organisations-UUID (Pflicht)")
	_ = fs.Parse(args)
	orgID, err := uuid.Parse(*org)
	if err != nil {
		fail("-org muss eine UUID sein")
	}
	keys, err := repo.ListByOrg(ctx, orgID)
	if err != nil {
		fail("%v", err)
	}
	for _, k := range keys {
		state := "aktiv"
		if k.RevokedAt != nil {
			state = "widerrufen"
		} else if k.ExpiresAt != nil && k.ExpiresAt.Before(time.Now()) {
			state = "abgelaufen"
		}
		eeg := "alle EEGs"
		if k.EegID != nil {
			eeg = k.EegID.String()
		}
		last := "nie"
		if k.LastUsedAt != nil {
			last = k.LastUsedAt.Format(time.RFC3339)
		}
		fmt.Printf("%s  %-12s %-10s %-36s zuletzt: %s  [%s]  %s\n", k.ID, k.KeyPrefix, state, eeg, last, strings.Join(k.Scopes, ","), k.Name)
	}
}

func revoke(ctx context.Context, repo *repository.APIKeyRepository, args []string) {
	fs := flag.NewFlagSet("revoke", flag.ExitOnError)
	org := fs.String("org", "", "Organisations-UUID (Pflicht)")
	id := fs.String("id", "", "Schlüssel-UUID (Pflicht)")
	_ = fs.Parse(args)
	orgID, err := uuid.Parse(*org)
	if err != nil {
		fail("-org muss eine UUID sein")
	}
	keyID, err := uuid.Parse(*id)
	if err != nil {
		fail("-id muss eine UUID sein")
	}
	if err := repo.Revoke(ctx, orgID, keyID); err != nil {
		fail("%v", err)
	}
	fmt.Println("Schlüssel widerrufen.")
}

// usageCmd gibt Zugriffe und erzeugte Rechnungen je Monat und EEG aus (Grundlage der Abrechnung).
// -from/-to sind Monate (YYYY-MM, -to einschließlich); Standard: aktueller Monat. -csv für Weiterverarbeitung.
func usageCmd(ctx context.Context, repo *repository.ServiceAuditRepository, args []string) {
	fs := flag.NewFlagSet("usage", flag.ExitOnError)
	org := fs.String("org", "", "Organisations-UUID (Pflicht)")
	id := fs.String("id", "", "Schlüssel-UUID (Pflicht)")
	from := fs.String("from", "", "erster Monat YYYY-MM (Standard: aktueller Monat)")
	to := fs.String("to", "", "letzter Monat YYYY-MM, einschließlich (Standard: wie -from)")
	csv := fs.Bool("csv", false, "CSV statt Tabelle")
	_ = fs.Parse(args)
	orgID, err := uuid.Parse(*org)
	if err != nil {
		fail("-org muss eine UUID sein")
	}
	keyID, err := uuid.Parse(*id)
	if err != nil {
		fail("-id muss eine UUID sein")
	}
	if *from == "" {
		*from = time.Now().Format("2006-01")
	}
	if *to == "" {
		*to = *from
	}
	f, err := time.Parse("2006-01", *from)
	if err != nil {
		fail("-from muss YYYY-MM sein")
	}
	t, err := time.Parse("2006-01", *to)
	if err != nil {
		fail("-to muss YYYY-MM sein")
	}
	rows, err := repo.UsageByKey(ctx, orgID, keyID, f, t.AddDate(0, 1, 0))
	if err != nil {
		fail("%v", err)
	}
	sep := "  "
	if *csv {
		sep = ";"
		fmt.Println("monat;eeg_id;eeg;aufrufe;schreibaufrufe;fehler;laeufe;rechnungen;gutschriften;finalisiert;storniert;summe_brutto_eur")
	} else {
		fmt.Printf("%-7s  %-36s  %8s %8s %6s  %6s %9s %7s %10s %9s %12s  %s\n",
			"Monat", "EEG", "Aufrufe", "Schreib.", "Fehler", "Läufe", "Rechnung.", "Gutschr", "finalisiert", "storniert", "Summe EUR", "EEG-Name")
	}
	var sum repository.KeyUsageRow
	for _, u := range rows {
		sum.Requests += u.Requests
		sum.Writes += u.Writes
		sum.Errors += u.Errors
		sum.Runs += u.Runs
		sum.Invoices += u.Invoices
		sum.CreditNotes += u.CreditNotes
		sum.Finalized += u.Finalized
		sum.Cancelled += u.Cancelled
		sum.TotalAmount += u.TotalAmount
		if *csv {
			fmt.Printf("%s%s%s%s%s%s%d%s%d%s%d%s%d%s%d%s%d%s%d%s%d%s%.2f\n", u.Month, sep, u.EegID, sep, u.EegName, sep,
				u.Requests, sep, u.Writes, sep, u.Errors, sep, u.Runs, sep, u.Invoices, sep, u.CreditNotes, sep, u.Finalized, sep, u.Cancelled, sep, u.TotalAmount)
			continue
		}
		fmt.Printf("%-7s  %-36s  %8d %8d %6d  %6d %9d %7d %10d %9d %12.2f  %s\n", u.Month, u.EegID, u.Requests, u.Writes, u.Errors,
			u.Runs, u.Invoices, u.CreditNotes, u.Finalized, u.Cancelled, u.TotalAmount, u.EegName)
	}
	if !*csv {
		fmt.Printf("%-7s  %-36s  %8d %8d %6d  %6d %9d %7d %10d %9d %12.2f\n", "Summe", "", sum.Requests, sum.Writes, sum.Errors,
			sum.Runs, sum.Invoices, sum.CreditNotes, sum.Finalized, sum.Cancelled, sum.TotalAmount)
		fmt.Println("Hinweis: EEG 00000000-… = Aufrufe ohne EEG-Bezug. Rechnungen ohne gelöschte Entwürfe; Monat = Anlage des Auftrags (Wiener Zeit).")
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Aufruf: apikey create|list|revoke|usage [Flags]  (Hilfe: apikey <befehl> -h)")
	os.Exit(2)
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "Fehler: "+format+"\n", a...)
	os.Exit(1)
}
