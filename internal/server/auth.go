package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

type requestCodeRequest struct {
	Email string `json:"email"`
}

func (s *Server) handleRequestCode(w http.ResponseWriter, r *http.Request) {
	var req requestCodeRequest
	// Always answer 204 so this endpoint cannot be used to enumerate users.
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	email := normalizeEmail(req.Email)
	if validEmail(email) {
		code, err := randomLoginCode()
		if err == nil {
			expires := s.nowTime().Add(loginCodeTTL)
			if err := s.ctrl.CreateLoginCode(r.Context(), email, hashToken(code), expires); err != nil {
				s.logDevLoginCode(email, code)
				s.fail(w, err)
				return
			}
			s.logDevLoginCode(email, code)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// logDevLoginCode records the dev OTP. The plain-text form is kept for tests
// and simple terminals; when a structured logger is configured it is emitted
// as JSON with the code under the "code" key.
func (s *Server) logDevLoginCode(email, code string) {
	if !s.cfg.DevMode {
		return
	}
	if s.logger != nil {
		s.logger.Info("dev login code", "email", email, "code", code)
		return
	}
	fmt.Fprintf(s.logw, "aran dev: login code for %s: %s\n", email, code)
}

type verifyRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

type userView struct {
	ID    types.ID `json:"id"`
	Email string   `json:"email"`
	Name  string   `json:"name"`
}

func viewUser(u types.User) userView {
	return userView{ID: u.ID, Email: u.Email, Name: u.Name}
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req verifyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	email := normalizeEmail(req.Email)
	code := strings.TrimSpace(req.Code)
	if !validEmail(email) || code == "" {
		writeError(w, http.StatusUnauthorized, "invalid_code", "invalid email or code")
		return
	}
	ctx := r.Context()
	now := s.nowTime()
	ok, err := s.ctrl.ConsumeLoginCode(ctx, email, hashToken(code), now)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusUnauthorized, "invalid_code", "invalid or expired code")
			return
		}
		s.fail(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code", "invalid or expired code")
		return
	}

	user, err := s.ctrl.UserByEmail(ctx, email)
	if err != nil {
		if isNotFound(err) {
			name := email
			if at := strings.IndexByte(email, '@'); at > 0 {
				name = email[:at]
			}
			user, err = s.ctrl.CreateUser(ctx, email, name)
			if err != nil {
				s.fail(w, err)
				return
			}
		} else {
			s.fail(w, err)
			return
		}
	}

	raw, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create session")
		return
	}
	expires := now.Add(sessionTTL)
	if err := s.ctrl.CreateSession(ctx, user.ID, hashToken(raw), expires); err != nil {
		s.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    raw,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   !s.cfg.DevMode,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"user": viewUser(user)})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		_ = s.ctrl.DeleteSession(r.Context(), hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   !s.cfg.DevMode,
		SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

type orgMembershipView struct {
	ID   types.ID   `json:"id"`
	Name string     `json:"name"`
	Role types.Role `json:"role"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	orgs, err := s.ctrl.OrgsForUser(r.Context(), p.user.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	views := make([]orgMembershipView, 0, len(orgs))
	for _, org := range orgs {
		m, err := s.ctrl.Membership(r.Context(), org.ID, p.user.ID)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			s.fail(w, err)
			return
		}
		views = append(views, orgMembershipView{ID: org.ID, Name: org.Name, Role: m.Role})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": viewUser(p.user),
		"orgs": views,
	})
}
