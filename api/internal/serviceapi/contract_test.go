package serviceapi

import (
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

// TestRoutesMatchOpenAPI stellt sicher, dass die registrierten Routen und api/docs/service-api.openapi.yaml
// deckungsgleich bleiben (Vertrag = Implementierung): jede Route steht im Vertrag und umgekehrt.
func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../docs/service-api.openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	spec := map[string]bool{}
	pathRe := regexp.MustCompile(`^  (/[^:]*):\s*$`)
	methodRe := regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	inPaths, cur := false, ""
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths:
			if m := pathRe.FindStringSubmatch(line); m != nil {
				cur = m[1]
			} else if m := methodRe.FindStringSubmatch(line); m != nil && cur != "" {
				spec[strings.ToUpper(m[1])+" "+cur] = true
			}
		}
	}
	if len(spec) < 40 {
		t.Fatalf("spec parsing found only %d operations", len(spec))
	}

	d := NewDeps(&fakeKeys{}, &fakeIdem{}, &fakeAudit{}, &fakeEEGs{})
	// Alle optionalen Routengruppen aktivieren (nur Registrierung, es werden keine Handler aufgerufen).
	d.Master = &MasterData{Tariffs: &repository.TariffRepository{}, Readings: &repository.ReadingRepository{}, Participations: &repository.ParticipationRepository{}}
	d.Billing = &BillingDeps{}
	d.Webhooks = &WebhookDeps{}
	r := chi.NewRouter()
	Mount(r, d)

	impl := map[string]bool{}
	_ = chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimPrefix(route, "/api/v1/service")
		route = strings.TrimSuffix(strings.ReplaceAll(route, "/*", ""), "/")
		if route == "" {
			route = "/"
		}
		impl[method+" "+route] = true
		return nil
	})

	var missingInSpec, missingInImpl []string
	for k := range impl {
		if !spec[k] {
			missingInSpec = append(missingInSpec, k)
		}
	}
	for k := range spec {
		if !impl[k] {
			missingInImpl = append(missingInImpl, k)
		}
	}
	sort.Strings(missingInSpec)
	sort.Strings(missingInImpl)
	if len(missingInSpec) > 0 || len(missingInImpl) > 0 {
		t.Fatalf("Vertrag und Routen weichen ab.\nIm Code, nicht im Vertrag: %v\nIm Vertrag, nicht im Code: %v", missingInSpec, missingInImpl)
	}
}
