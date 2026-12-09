package server

import (
	"net/http"

	"github.com/alexlm78/compte/internal/store"
)

func (s *Server) listCurrencies(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListCurrencies()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createCurrency(w http.ResponseWriter, r *http.Request) {
	var in store.CurrencyInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateCurrency(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) updateCurrency(w http.ResponseWriter, r *http.Request) {
	var in store.CurrencyInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateCurrency(r.PathValue("code"), in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) deleteCurrency(w http.ResponseWriter, r *http.Request) {
	respondNoContent(w, s.store.DeleteCurrency(r.PathValue("code")))
}
