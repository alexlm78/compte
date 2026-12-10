// Package server wires HTTP routes (JSON API + embedded static UI).
package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/alexlm78/compte/internal/auth"
	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/web"
)

type Server struct {
	store        *store.Store
	throttle     *auth.Throttle
	secureCookie bool
	rates        RateSource
	ecb          ECBSource
}

// Options configures the server.
type Options struct {
	SecureCookie bool       // set the Secure flag on the session cookie (use behind HTTPS)
	Rates        RateSource // official USD→GTQ rate provider; nil disables the Banguat endpoints
	ECB          ECBSource  // European Central Bank EUR rates; nil disables the ECB endpoints
}

func New(s *store.Store, opts Options) http.Handler {
	srv := &Server{store: s, throttle: auth.NewThrottle(5, 15*time.Minute), secureCookie: opts.SecureCookie, rates: opts.Rates, ecb: opts.ECB}
	mux := http.NewServeMux()

	// protected registers a route that requires a valid session.
	protected := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, srv.requireAuth(h)) }

	// public
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/login", srv.login)

	// authenticated
	protected("POST /api/logout", srv.logout)
	protected("GET /api/me", srv.me)
	protected("POST /api/password", srv.changePassword)
	protected("GET /api/currencies", srv.listCurrencies)
	protected("POST /api/currencies", srv.createCurrency)
	protected("PUT /api/currencies/{code}", srv.updateCurrency)
	protected("DELETE /api/currencies/{code}", srv.deleteCurrency)
	protected("GET /api/settings", srv.getSettings)
	protected("PUT /api/settings", srv.putSettings)
	protected("GET /api/summary", srv.summary)
	protected("GET /api/totals", srv.periodTotals)
	protected("GET /api/spending", srv.spending)
	protected("GET /api/exchange-rates", srv.listRates)
	protected("POST /api/exchange-rates", srv.createRate)
	protected("DELETE /api/exchange-rates/{id}", srv.deleteRate)
	protected("GET /api/exchange-rates/banguat", srv.previewBanguat)
	protected("POST /api/exchange-rates/banguat", srv.saveBanguat)
	protected("GET /api/exchange-rates/ecb", srv.previewECB)
	protected("POST /api/exchange-rates/ecb", srv.saveECB)
	protected("GET /api/accounts", srv.listAccounts)
	protected("POST /api/accounts", srv.createAccount)
	protected("PUT /api/accounts/{id}", srv.updateAccount)
	protected("DELETE /api/accounts/{id}", srv.deleteAccount)
	protected("GET /api/transactions", srv.listTransactions)
	protected("GET /api/export/transactions.csv", srv.exportTransactions)
	protected("GET /api/export/accounts.csv", srv.exportAccounts)
	protected("POST /api/transactions", srv.createTransaction)
	protected("PUT /api/transactions/{id}", srv.updateTransaction)
	protected("DELETE /api/transactions/{id}", srv.deleteTransaction)
	protected("GET /api/calendar", srv.calendar)
	protected("POST /api/transfers", srv.createTransfer)
	protected("GET /api/colors", srv.listColors)
	protected("PUT /api/colors/{kind}", srv.setColor)
	protected("GET /api/categories", srv.listCategories)
	protected("POST /api/categories", srv.createCategory)
	protected("PUT /api/categories/{id}", srv.updateCategory)
	protected("DELETE /api/categories/{id}", srv.deleteCategory)
	protected("GET /api/budgets", srv.listBudgets)
	protected("POST /api/budgets", srv.createBudget)
	protected("PUT /api/budgets/{id}", srv.updateBudget)
	protected("DELETE /api/budgets/{id}", srv.deleteBudget)
	protected("GET /api/scheduled-payments", srv.listScheduled)
	protected("POST /api/scheduled-payments", srv.createScheduled)
	protected("PUT /api/scheduled-payments/{id}", srv.updateScheduled)
	protected("DELETE /api/scheduled-payments/{id}", srv.deleteScheduled)
	protected("POST /api/scheduled-payments/{id}/apply", srv.applyScheduled)
	protected("GET /api/reminders", srv.listReminders)

	// Static files are public (no data); the JS redirects to /login.html on 401.
	mux.Handle("/", http.FileServerFS(web.Static))
	return logging(csrfGuard(securityHeaders(mux)))
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	var v []store.Account
	var err error
	if r.URL.Query().Get("all") == "1" { // include archived
		v, err = s.store.ListAllAccounts()
	} else {
		v, err = s.store.ListAccounts()
	}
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
	v, err := s.store.ListTransactionsRange(acc, r.URL.Query().Get("from"), r.URL.Query().Get("to"), lim)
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
		PaidOn     string `json:"paid_on"`
		Rate       string `json:"rate"`        // only for payments billed in another currency
		RateSource string `json:"rate_source"` // manual | banguat | ecb
	}
	_ = json.NewDecoder(r.Body).Decode(&in) // body optional
	v, err := s.store.ApplyPaymentWithRate(id, in.PaidOn, in.Rate, in.RateSource)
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
	case errors.Is(err, store.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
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
