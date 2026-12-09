package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/alexlm78/compte/internal/ecb"
	"github.com/alexlm78/compte/internal/store"
)

// ECBSource is the European Central Bank rate provider. An interface so tests can fake it.
type ECBSource interface {
	Latest(ctx context.Context) ([]ecb.Rate, error)
}

// fetchECB asks the ECB and keeps only the EUR→X pairs whose X the app has as a currency.
// Upstream details are logged, not leaked to the client. ok=false means a response was already sent.
func (s *Server) fetchECB(w http.ResponseWriter, r *http.Request) ([]ecb.Rate, bool) {
	if s.ecb == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "el BCE no está configurado"})
		return nil, false
	}
	currencies, err := s.store.ListCurrencies()
	if err != nil {
		respond(w, nil, err, http.StatusOK)
		return nil, false
	}
	have := map[string]bool{}
	for _, c := range currencies {
		have[c.Code] = true
	}
	if !have["EUR"] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "el BCE publica tipos contra el EUR: agrega primero la moneda EUR"})
		return nil, false
	}
	all, err := s.ecb.Latest(r.Context())
	if err != nil {
		slog.Warn("ecb lookup failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "no se pudo consultar el BCE; escribe el tipo de cambio manualmente"})
		return nil, false
	}
	out := []ecb.Rate{}
	for _, rate := range all {
		if rate.To != "EUR" && have[rate.To] {
			out = append(out, rate)
		}
	}
	return out, true
}

// previewECB returns the rates that would be saved, without saving them.
func (s *Server) previewECB(w http.ResponseWriter, r *http.Request) {
	rates, ok := s.fetchECB(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": "ecb", "rates": rates})
}

// saveECB stores every EUR→X rate for the app's currencies in the history (source ecb).
func (s *Server) saveECB(w http.ResponseWriter, r *http.Request) {
	rates, ok := s.fetchECB(w, r)
	if !ok {
		return
	}
	saved := []store.ExchangeRate{}
	for _, rate := range rates {
		v, err := s.store.SaveRate(store.RateInput{From: rate.From, To: rate.To, Rate: rate.Rate, Source: "ecb", Date: rate.Date})
		if err != nil {
			respond(w, nil, err, http.StatusCreated)
			return
		}
		saved = append(saved, v)
	}
	writeJSON(w, http.StatusCreated, saved)
}
