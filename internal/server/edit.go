package server

import (
	"net/http"

	"github.com/alexlm78/compte/internal/store"
)

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.Account
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateAccount(id, in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteAccount(id))
}

func (s *Server) updateTransaction(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.Transaction
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateTransaction(id, in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteTransaction(id))
}

func (s *Server) updateScheduled(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.ScheduledPayment
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateScheduledPayment(id, in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) deleteScheduled(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteScheduledPayment(id))
}
