package server

import (
	"net/http"

	"github.com/alexlm78/compte/internal/store"
)

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.GetSettings()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var in store.SettingsInput
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.SetSettings(in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) periodTotals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := s.store.PeriodTotals(q.Get("from"), q.Get("to"))
	respond(w, v, err, http.StatusOK)
}

func (s *Server) spending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := s.store.SpendingByCategory(q.Get("from"), q.Get("to"))
	respond(w, v, err, http.StatusOK)
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.Summary()
	respond(w, v, err, http.StatusOK)
}
