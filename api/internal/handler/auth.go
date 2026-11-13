package handler

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/lutzerb/eegabrechnung/internal/auth"
	"github.com/lutzerb/eegabrechnung/internal/repository"
)

type AuthHandler struct {
	userRepo *repository.UserRepository
	secret   string
	// failLimit counts failed logins per e-mail address (independent of the client IP, which
	// can be rotated or shared); nil = off.
	failLimit failureLimiter
}

// failureLimiter is the part of the rate limiter the login uses (see middleware.NewIPRateLimiter).
type failureLimiter interface {
	Exceeded(key string) bool
	Allow(key string) bool
}

func NewAuthHandler(userRepo *repository.UserRepository, secret string) *AuthHandler {
	return &AuthHandler{userRepo: userRepo, secret: secret}
}

// SetFailureLimit limits failed logins per e-mail address.
func (h *AuthHandler) SetFailureLimit(l failureLimiter) { h.failLimit = l }

// Login godoc
// @Summary     Authenticate user
// @Description Validates email/password credentials and returns a signed JWT together with basic user information.
// @Tags        Auth
// @Accept      json
// @Produce     json
// @Param       credentials  body  object{email=string,password=string}  true  "Login credentials"
// @Success     200  {object}  object{token=string,user=object{id=string,email=string,name=string,organization_id=string,role=string}}  "JWT token and user info"
// @Failure     400  {object}  map[string]string  "Bad request"
// @Failure     401  {object}  map[string]string  "Invalid credentials"
// @Failure     500  {object}  map[string]string  "Internal error"
// @Router      /auth/login [post]
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}

	failKey := strings.ToLower(strings.TrimSpace(req.Email))
	if h.failLimit != nil && h.failLimit.Exceeded(failKey) {
		w.Header().Set("Retry-After", "900")
		jsonError(w, "too many failed attempts, try again later", http.StatusTooManyRequests)
		return
	}
	fail := func() {
		if h.failLimit != nil {
			h.failLimit.Allow(failKey)
		}
		jsonError(w, "invalid credentials", http.StatusUnauthorized)
	}

	user, err := h.userRepo.GetByEmail(r.Context(), req.Email)
	if err != nil {
		fail()
		return
	}

	if !auth.CheckPassword(user.PasswordHash, req.Password) {
		fail()
		return
	}

	token, err := auth.SignToken(h.secret, user.ID, user.OrganizationID, user.Role, 8*time.Hour)
	if err != nil {
		jsonError(w, "failed to create token", http.StatusInternalServerError)
		return
	}

	jsonOK(w, map[string]any{
		"token": token,
		"user": map[string]any{
			"id":              user.ID,
			"email":           user.Email,
			"name":            user.Name,
			"organization_id": user.OrganizationID,
			"role":            user.Role,
		},
	})
}
