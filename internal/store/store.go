// Package store holds all SQL access. Handlers never touch *sql.DB directly.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const DateLayout = "2006-01-02"

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid input")
)

type Store struct{ DB *sql.DB }

func New(db *sql.DB) *Store { return &Store{DB: db} }

// ---------- currencies ----------

type Currency struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	MinorUnit int    `json:"minor_unit"`
}

func (s *Store) ListCurrencies() ([]Currency, error) {
	rows, err := s.DB.Query(`SELECT code, name, minor_unit FROM currencies ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Currency{}
	for rows.Next() {
		var c Currency
		if err := rows.Scan(&c.Code, &c.Name, &c.MinorUnit); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------- accounts ----------

type Account struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	CurrencyCode string `json:"currency_code"`
	OpeningMinor int64  `json:"opening_minor"`
	BalanceMinor int64  `json:"balance_minor"`
}

func (s *Store) CreateAccount(a Account) (Account, error) {
	if a.Name == "" || a.CurrencyCode == "" {
		return a, fmt.Errorf("%w: name and currency_code required", ErrInvalid)
	}
	if a.Kind == "" {
		a.Kind = "checking"
	}
	res, err := s.DB.Exec(
		`INSERT INTO accounts (name, kind, currency_code, opening_minor) VALUES (?,?,?,?)`,
		a.Name, a.Kind, a.CurrencyCode, a.OpeningMinor)
	if err != nil {
		return a, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	a.ID, _ = res.LastInsertId()
	a.BalanceMinor = a.OpeningMinor
	return a, nil
}

func (s *Store) ListAccounts() ([]Account, error) {
	rows, err := s.DB.Query(`
		SELECT a.id, a.name, a.kind, a.currency_code, a.opening_minor,
		       a.opening_minor + COALESCE(SUM(CASE t.kind WHEN 'income' THEN t.amount_minor
		                                                 ELSE -t.amount_minor END), 0)
		FROM accounts a LEFT JOIN transactions t ON t.account_id = a.id
		WHERE a.archived = 0
		GROUP BY a.id ORDER BY a.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.CurrencyCode, &a.OpeningMinor, &a.BalanceMinor); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------- transactions ----------

type Transaction struct {
	ID          int64  `json:"id"`
	AccountID   int64  `json:"account_id"`
	CategoryID  *int64 `json:"category_id,omitempty"`
	BudgetID    *int64 `json:"budget_id,omitempty"`
	Kind        string `json:"kind"` // expense | income | payment
	AmountMinor int64  `json:"amount_minor"`
	Description string `json:"description"`
	OccurredOn  string `json:"occurred_on"`
}

func (s *Store) CreateTransaction(t Transaction) (Transaction, error) {
	return createTransaction(s.DB, t)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func createTransaction(e execer, t Transaction) (Transaction, error) {
	if t.AmountMinor <= 0 {
		return t, fmt.Errorf("%w: amount_minor must be > 0", ErrInvalid)
	}
	if t.OccurredOn == "" {
		t.OccurredOn = time.Now().Format(DateLayout)
	}
	res, err := e.Exec(
		`INSERT INTO transactions (account_id, category_id, budget_id, kind, amount_minor, description, occurred_on)
		 VALUES (?,?,?,?,?,?,?)`,
		t.AccountID, t.CategoryID, t.BudgetID, t.Kind, t.AmountMinor, t.Description, t.OccurredOn)
	if err != nil {
		return t, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

func (s *Store) ListTransactions(accountID int64, limit int) ([]Transaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.Query(`
		SELECT id, account_id, category_id, budget_id, kind, amount_minor, description, occurred_on
		FROM transactions WHERE (? = 0 OR account_id = ?)
		ORDER BY occurred_on DESC, id DESC LIMIT ?`, accountID, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.AccountID, &t.CategoryID, &t.BudgetID, &t.Kind,
			&t.AmountMinor, &t.Description, &t.OccurredOn); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------- budgets ----------

type BudgetStatus struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	LimitMinor   int64  `json:"limit_minor"`
	SpentMinor   int64  `json:"spent_minor"`
	RemainingMin int64  `json:"remaining_minor"`
	Over         bool   `json:"over"`
}

// BudgetStatuses validates spending against each budget: expenses/payments
// linked to the budget (budget_id) inside its period.
func (s *Store) BudgetStatuses() ([]BudgetStatus, error) {
	rows, err := s.DB.Query(`
		SELECT b.id, b.name, b.limit_minor,
		       COALESCE(SUM(t.amount_minor), 0)
		FROM budgets b
		LEFT JOIN transactions t ON t.budget_id = b.id
		     AND t.kind IN ('expense','payment')
		     AND t.occurred_on BETWEEN b.period_start AND b.period_end
		GROUP BY b.id ORDER BY b.period_start DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BudgetStatus{}
	for rows.Next() {
		var b BudgetStatus
		if err := rows.Scan(&b.ID, &b.Name, &b.LimitMinor, &b.SpentMinor); err != nil {
			return nil, err
		}
		b.RemainingMin = b.LimitMinor - b.SpentMinor
		b.Over = b.RemainingMin < 0
		out = append(out, b)
	}
	return out, rows.Err()
}
