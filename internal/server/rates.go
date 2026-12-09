package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/alexlm78/compte/internal/banguat"
	"github.com/alexlm78/compte/internal/store"
)

// RateSource is the official-rate provider (Banco de Guatemala). An interface so tests can fake it.
type RateSource interface {
	Today(ctx context.Context) (banguat.Rate, error)
}

func (s *Server) listRates(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListRates()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createRate(w http.ResponseWriter, r *http.Request) {
	var in store.RateInput
	if !decode(w, r, &in) {
		return
	}
	in.Source = "manual" // this endpoint is for typed rates; Banguat has its own
	v, err := s.store.SaveRate(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) deleteRate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteRate(id))
}

// fetchBanguat asks the official service; upstream details are logged, not leaked to the client.
func (s *Server) fetchBanguat(w http.ResponseWriter, r *http.Request) (banguat.Rate, bool) {
	if s.rates == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Banguat no está configurado"})
		return banguat.Rate{}, false
	}
	rate, err := s.rates.Today(r.Context())
	if err != nil {
		slog.Warn("banguat lookup failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "no se pudo consultar el Banguat; escribe el tipo de cambio manualmente"})
		return banguat.Rate{}, false
	}
	return rate, true
}

// previewBanguat returns today's official rate without saving it (the UI fills the form with it).
func (s *Server) previewBanguat(w http.ResponseWriter, r *http.Request) {
	if rate, ok := s.fetchBanguat(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]string{
			"from": rate.From, "to": rate.To, "rate": rate.Rate, "rate_date": rate.Date, "source": "banguat",
		})
	}
}

// saveBanguat fetches today's official rate and stores it in the history.
func (s *Server) saveBanguat(w http.ResponseWriter, r *http.Request) {
	rate, ok := s.fetchBanguat(w, r)
	if !ok {
		return
	}
	v, err := s.store.SaveRate(store.RateInput{From: rate.From, To: rate.To, Rate: rate.Rate, Source: "banguat", Date: rate.Date})
	respond(w, v, err, http.StatusCreated)
}
