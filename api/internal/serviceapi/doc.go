// Package serviceapi stellt die Abrechnungs-Schnittstelle für externe Systeme bereit
// (Namespace /api/v1/service, Authentifizierung per X-API-Key, Scopes, Idempotenz,
// Fehlerformat nach RFC 9457). Die Handler sind dünne Adapter auf die vorhandenen
// Services und Repositories (billing, invoice, sepa, repository) — keine eigene
// Abrechnungslogik.
package serviceapi
