// Package server wires HTTP routes (JSON API + embedded static UI).
package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/web"
)

type Server struct{ store *store.Store }

func New(s *store.Store) http.Handler {
	srv := &Server{store: s}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/currencies", func(w http.ResponseWriter, r *http.Request) {
		v, err := srv.store.ListCurrencies()
		respond(w, v, err, http.StatusOK)
	})
	mux.HandleFunc("GET /api/accounts", srv.listAccounts)
	mux.HandleFunc("POST /api/accounts", srv.createAccount)
	mux.HandleFunc("GET /api/transactions", srv.listTransactions)
	mux.HandleFunc("POST /api/transactions", srv.createTransaction)
	mux.HandleFunc("GET /api/budgets", srv.listBudgets)
	mux.HandleFunc("GET /api/scheduled-payments", srv.listScheduled)
	mux.HandleFunc("POST /api/scheduled-payments", srv.createScheduled)
	mux.HandleFunc("POST /api/scheduled-payments/{id}/apply", srv.applyScheduled)
	mux.HandleFunc("GET /api/reminders", srv.listReminders)

	mux.Handle("/", http.FileServerFS(web.Static))
	return logging(mux)
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListAccounts()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var in store.Account
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateAccount(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) listTransactions(w http.ResponseWriter, r *http.Request) {
	acc, _ := strconv.ParseInt(r.URL.Query().Get("account_id"), 10, 64)
	lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	v, err := s.store.ListTransactions(acc, lim)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createTransaction(w http.ResponseWriter, r *http.Request) {
	var in store.Transaction
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateTransaction(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) listBudgets(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.BudgetStatuses()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) listScheduled(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListScheduledPayments()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createScheduled(w http.ResponseWriter, r *http.Request) {
	var in store.ScheduledPayment
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateScheduledPayment(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) applyScheduled(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad id"})
		return
	}
	var in struct {
		PaidOn string `json:"paid_on"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in) // body optional
	v, err := s.store.ApplyPayment(id, in.PaidOn)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) listReminders(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.PendingReminders()
	respond(w, v, err, http.StatusOK)
}

// ---------- helpers ----------

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return false
	}
	return true
}

func respond(w http.ResponseWriter, v any, err error, okStatus int) {
	switch {
	case err == nil:
		writeJSON(w, okStatus, v)
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, store.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		slog.Error("request failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slog.Info("http", "method", r.Method, "path", r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
