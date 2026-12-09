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
	// ErrConflict: the request is valid but the current state forbids it (e.g. deleting something in use).
	ErrConflict = errors.New("conflict")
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
	Archived     bool   `json:"archived"`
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

// ListAccounts returns active (non-archived) accounts.
func (s *Store) ListAccounts() ([]Account, error) { return s.listAccounts(false) }

// ListAllAccounts includes archived accounts.
func (s *Store) ListAllAccounts() ([]Account, error) { return s.listAccounts(true) }

func (s *Store) listAccounts(includeArchived bool) ([]Account, error) {
	all := 0
	if includeArchived {
		all = 1
	}
	rows, err := s.DB.Query(`
		SELECT a.id, a.name, a.kind, a.currency_code, a.opening_minor,
		       a.opening_minor + COALESCE(SUM(CASE t.kind WHEN 'income' THEN t.amount_minor
		                                                 ELSE -t.amount_minor END), 0),
		       a.archived
		FROM accounts a LEFT JOIN transactions t ON t.account_id = a.id
		WHERE (? = 1 OR a.archived = 0)
		GROUP BY a.id ORDER BY a.archived, a.name`, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.CurrencyCode, &a.OpeningMinor, &a.BalanceMinor, &a.Archived); err != nil {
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
	// Read-only, set by the server: shared by both legs of a transfer.
	TransferGroup *string `json:"transfer_group,omitempty"`
	// Type is the display type: payment | expense | income | transfer.
	Type string `json:"type"`
}

func (s *Store) CreateTransaction(t Transaction) (Transaction, error) {
	if err := s.checkBudgetCurrency(t.AccountID, t.BudgetID); err != nil {
		return t, err
	}
	return createTransaction(s.DB, t)
}

// checkBudgetCurrency: a transaction linked to a budget must use the same currency as that budget.
func (s *Store) checkBudgetCurrency(accountID int64, budgetID *int64) error {
	if budgetID == nil {
		return nil
	}
	var accCur, budCur string
	err := s.DB.QueryRow(`SELECT a.currency_code, b.currency_code
		FROM accounts a, budgets b WHERE a.id = ? AND b.id = ?`, accountID, *budgetID).
		Scan(&accCur, &budCur)
	if err != nil {
		return fmt.Errorf("%w: unknown account or budget", ErrInvalid)
	}
	if accCur != budCur {
		return fmt.Errorf("%w: account currency %s differs from budget currency %s", ErrInvalid, accCur, budCur)
	}
	return nil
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
	t.TransferGroup, t.Type = nil, t.Kind
	return t, nil
}

func (s *Store) ListTransactions(accountID int64, limit int) ([]Transaction, error) {
	return s.ListTransactionsRange(accountID, "", "", limit)
}

// ListTransactionsRange lists newest first. from/to (YYYY-MM-DD, inclusive) are optional.
func (s *Store) ListTransactionsRange(accountID int64, from, to string, limit int) ([]Transaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.Query(`
		SELECT id, account_id, category_id, budget_id, kind, amount_minor, description, occurred_on,
		       transfer_group, CASE WHEN transfer_group IS NOT NULL THEN 'transfer' ELSE kind END
		FROM transactions
		WHERE (? = 0 OR account_id = ?) AND (? = '' OR occurred_on >= ?) AND (? = '' OR occurred_on <= ?)
		ORDER BY occurred_on DESC, id DESC LIMIT ?`,
		accountID, accountID, from, from, to, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Transaction{}
	for rows.Next() {
		var t Transaction
		if err := rows.Scan(&t.ID, &t.AccountID, &t.CategoryID, &t.BudgetID, &t.Kind,
			&t.AmountMinor, &t.Description, &t.OccurredOn, &t.TransferGroup, &t.Type); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------- budgets ----------

// Budget CRUD and status live in budgets.go.
