package handler

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lutzerb/eegabrechnung/internal/domain"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

func TestAppBackendMemberStatus(t *testing.T) {
	org, other := uuid.New(), uuid.New()
	b := &repository.AppBackend{ID: uuid.New(), OrganizationID: org}
	m := &domain.Member{ID: uuid.New(), EegID: uuid.New()}
	own := &domain.EEG{OrganizationID: org}
	foreign := &domain.EEG{OrganizationID: other}
	notFound := fmt.Errorf("scan: %w", pgx.ErrNoRows)
	cases := []struct {
		name      string
		b         *repository.AppBackend
		member    *domain.Member
		memberErr error
		eeg       *domain.EEG
		eegErr    error
		want      int
	}{
		{"eigene Organisation", b, m, nil, own, nil, http.StatusOK},
		{"fremde Organisation wie unbekannt", b, m, nil, foreign, nil, http.StatusNotFound},
		{"unbekannte member_ref", b, nil, notFound, nil, nil, http.StatusNotFound},
		{"Datenbankfehler beim Mitglied", b, nil, errors.New("connection refused"), nil, nil, http.StatusInternalServerError},
		{"Datenbankfehler bei der EEG", b, m, nil, nil, errors.New("timeout"), http.StatusInternalServerError},
		{"ohne Backend", nil, m, nil, own, nil, http.StatusNotFound},
	}
	for _, c := range cases {
		if got := appBackendMemberStatus(c.b, c.member, c.memberErr, c.eeg, c.eegErr); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
