package server

import (
	"net/http"
	"strconv"

	"github.com/alexlm78/compte/internal/store"
)

func (s *Server) listCategories(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.ListCategories()
	respond(w, v, err, http.StatusOK)
}

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) {
	var in store.Category
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateCategory(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) updateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.Category
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateCategory(id, in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) updateBudget(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in store.Budget
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.UpdateBudget(id, in)
	respond(w, v, err, http.StatusOK)
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteCategory(id))
}

func (s *Server) createBudget(w http.ResponseWriter, r *http.Request) {
	var in store.Budget
	if !decode(w, r, &in) {
		return
	}
	v, err := s.store.CreateBudget(in)
	respond(w, v, err, http.StatusCreated)
}

func (s *Server) deleteBudget(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	respondNoContent(w, s.store.DeleteBudget(id))
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad id"})
		return 0, false
	}
	return id, true
}

// respondNoContent maps a delete result to 204 or the usual error statuses.
func respondNoContent(w http.ResponseWriter, err error) {
	if err != nil {
		respond(w, nil, err, 0)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
