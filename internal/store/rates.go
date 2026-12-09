package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alexlm78/compte/internal/money"
)

// ExchangeRate: Rate is units of To per 1 From.
type ExchangeRate struct {
	ID     int64  `json:"id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Rate   string `json:"rate"`
	Source string `json:"source"` // manual | banguat | ecb
	Date   string `json:"rate_date"`
	RateE8 int64  `json:"-"`
}

type RateInput struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Rate   string `json:"rate"`
	Source string `json:"source"`
	Date   string `json:"rate_date"`
}

func validSource(s string) bool { return s == "manual" || s == "banguat" || s == "ecb" }

const rateCols = `id, from_code, to_code, rate_e8, source, rate_date`

func scanRate(sc interface{ Scan(...any) error }) (ExchangeRate, error) {
	var r ExchangeRate
	err := sc.Scan(&r.ID, &r.From, &r.To, &r.RateE8, &r.Source, &r.Date)
	r.Rate = money.FormatRate(r.RateE8)
	return r, err
}

// SaveRate stores a rate after validating the pair, the number and the date.
func (s *Store) SaveRate(in RateInput) (ExchangeRate, error) {
	return saveRate(s.DB, in)
}

type queryExecer interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

func saveRate(db queryExecer, in RateInput) (ExchangeRate, error) {
	from, to := strings.ToUpper(strings.TrimSpace(in.From)), strings.ToUpper(strings.TrimSpace(in.To))
	if from == to {
		return ExchangeRate{}, fmt.Errorf("%w: from and to currencies must differ", ErrInvalid)
	}
	e8, err := money.ParseRate(in.Rate)
	if err != nil {
		return ExchangeRate{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	src := in.Source
	if src == "" {
		src = "manual"
	}
	if !validSource(src) {
		return ExchangeRate{}, fmt.Errorf("%w: source must be manual, banguat or ecb", ErrInvalid)
	}
	date := in.Date
	if date == "" {
		date = time.Now().Format(DateLayout)
	}
	if !validDate(date) {
		return ExchangeRate{}, fmt.Errorf("%w: rate_date must be YYYY-MM-DD", ErrInvalid)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM currencies WHERE code IN (?, ?)`, from, to).Scan(&n); err != nil {
		return ExchangeRate{}, err
	}
	if n != 2 {
		return ExchangeRate{}, fmt.Errorf("%w: unknown currency", ErrInvalid)
	}
	res, err := db.Exec(`INSERT INTO exchange_rates (from_code, to_code, rate_e8, source, rate_date) VALUES (?,?,?,?,?)`,
		from, to, e8, src, date)
	if err != nil {
		return ExchangeRate{}, err
	}
	id, _ := res.LastInsertId()
	return ExchangeRate{ID: id, From: from, To: to, Rate: money.FormatRate(e8), RateE8: e8, Source: src, Date: date}, nil
}

// ListRates returns the history, newest first.
func (s *Store) ListRates() ([]ExchangeRate, error) {
	rows, err := s.DB.Query(`SELECT ` + rateCols + ` FROM exchange_rates ORDER BY rate_date DESC, id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExchangeRate{}
	for rows.Next() {
		r, err := scanRate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteRate(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM exchange_rates WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// latestRate finds the current rate for from→to: the newest stored row for that
// pair, or for the reverse pair (then inverse is true). Newest wins; on a tie
// the direct pair does.
func latestRate(db queryExecer, from, to string) (r ExchangeRate, inverse bool, err error) {
	direct, derr := scanRate(db.QueryRow(`SELECT `+rateCols+` FROM exchange_rates
		WHERE from_code = ? AND to_code = ? ORDER BY rate_date DESC, id DESC LIMIT 1`, from, to))
	rev, rerr := scanRate(db.QueryRow(`SELECT `+rateCols+` FROM exchange_rates
		WHERE from_code = ? AND to_code = ? ORDER BY rate_date DESC, id DESC LIMIT 1`, to, from))
	for _, e := range []error{derr, rerr} {
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return r, false, e
		}
	}
	switch {
	case derr != nil && rerr != nil:
		return r, false, ErrNotFound
	case derr != nil:
		return rev, true, nil
	case rerr != nil:
		return direct, false, nil
	case rev.Date > direct.Date:
		return rev, true, nil
	}
	return direct, false, nil
}
