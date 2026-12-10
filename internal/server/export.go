package server

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"
)

// writeCSV sends rows as a download. A UTF-8 BOM makes Excel read accents correctly.
func writeCSV(w http.ResponseWriter, name string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+"-"+time.Now().Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	_ = cw.WriteAll(rows) // flushes
}

func (s *Server) exportTransactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	acc, _ := strconv.ParseInt(q.Get("account_id"), 10, 64)
	rows, err := s.store.ExportTransactions(acc, q.Get("from"), q.Get("to"))
	if err != nil {
		respond(w, nil, err, 0)
		return
	}
	writeCSV(w, "movimientos", rows)
}

func (s *Server) exportAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ExportAccounts()
	if err != nil {
		respond(w, nil, err, 0)
		return
	}
	writeCSV(w, "cuentas", rows)
}
