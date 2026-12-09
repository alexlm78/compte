package server

import (
	"net/http"
	"time"

	"github.com/alexlm78/compte/internal/store"
)

func (s *Server) calendar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := s.store.Calendar(q.Get("from"), q.Get("to"), time.Now())
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request) {
	var in store.Transfer
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateTransfer(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) listColors(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListKindColors()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) setColor(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Color string `json:"color"`
	}
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.SetKindColor(r.PathValue("kind"), in.Color)
	respond(w, v, err, http.StatusOK)
}
