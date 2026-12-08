package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/alexlm78/compte/internal/auth"
	"github.com/alexlm78/compte/internal/store"
)

const cookieName = "compte_session"

type ctxKey struct{}

func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || c.Value == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		u, err := s.store.UserBySession(auth.HashToken(c.Value), time.Now())
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.clearCookie(w)
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			respond(w, nil, err, 0)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	key := email + "|" + clientIP(r)

	if s.throttle.Blocked(key) {
		w.Header().Set("Retry-After", "900")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiados intentos, espera unos minutos"})
		return
	}

	u, err := s.store.UserByEmail(email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		auth.BurnTime(in.Password) // equalize timing with the found-user path
	case err != nil:
		respond(w, nil, err, 0)
		return
	}
	if err != nil || !auth.CheckPassword(u.PasswordHash, in.Password) {
		s.throttle.Fail(key)
		// Same message for unknown email and wrong password.
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "correo o contraseña incorrectos"})
		return
	}
	s.throttle.Reset(key)

	token, hash, err := auth.NewToken()
	if err != nil {
		respond(w, nil, err, 0)
		return
	}
	expires := time.Now().Add(auth.SessionTTL)
	if err := s.store.CreateSession(u.ID, hash, expires); err != nil {
		respond(w, nil, err, 0)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		_ = s.store.DeleteSession(auth.HashToken(c.Value))
	}
	s.clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// changePassword verifies the current password (throttled per user), applies
// the password policy, stores the new hash and revokes all other sessions.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &in) {
		return
	}
	u := r.Context().Value(ctxKey{}).(store.User)
	key := "pw|" + strconv.FormatInt(u.ID, 10)

	if s.throttle.Blocked(key) {
		w.Header().Set("Retry-After", "900")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "demasiados intentos, espera unos minutos"})
		return
	}
	// 403 (not 401): the session is valid; 401 would make the UI log out.
	if !auth.CheckPassword(u.PasswordHash, in.Current) {
		s.throttle.Fail(key)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "la contraseña actual es incorrecta"})
		return
	}
	s.throttle.Reset(key)

	if err := auth.ValidateNewPassword(in.New, in.Current, u.Email); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	hash, err := auth.HashPassword(in.New)
	if err != nil {
		respond(w, nil, err, 0)
		return
	}
	c, _ := r.Cookie(cookieName) // present: requireAuth already validated it
	if err := s.store.ChangePassword(u.ID, hash, auth.HashToken(c.Value)); err != nil {
		respond(w, nil, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, r.Context().Value(ctxKey{}))
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteLaxMode,
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// csrfGuard blocks cross-site state-changing requests: the Origin (when sent)
// must match Host, and bodies must be JSON (browsers can't send that
// cross-site from a plain form). Complements SameSite=Lax on the cookie.
func csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed"})
					return
				}
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "content-type must be application/json"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}
