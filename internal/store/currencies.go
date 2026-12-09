package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Currency plus how much of the app uses it. Counts let the UI show what a
// currency is attached to and why it can't be removed or re-scaled.
type Currency struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	MinorUnit    int    `json:"minor_unit"`
	Accounts     int    `json:"accounts"`
	Budgets      int    `json:"budgets"`
	Scheduled    int    `json:"scheduled"`    // scheduled payments (via their account)
	Transactions int    `json:"transactions"` // movements (via their account)
	Charges      int    `json:"charges"`      // payments and movements billed in this currency while paid from an account in another
}

// CurrencyInput: MinorUnit is a pointer so 0 decimals (JPY) is distinguishable from "omitted".
type CurrencyInput struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	MinorUnit *int   `json:"minor_unit"`
}

var currencyCodeRe = regexp.MustCompile(`^[A-Z]{3}$`)

const currencySelect = `
	SELECT c.code, c.name, c.minor_unit,
	  (SELECT COUNT(*) FROM accounts a WHERE a.currency_code = c.code),
	  (SELECT COUNT(*) FROM budgets b WHERE b.currency_code = c.code),
	  (SELECT COUNT(*) FROM scheduled_payments p JOIN accounts a ON a.id = p.account_id WHERE a.currency_code = c.code),
	  (SELECT COUNT(*) FROM transactions t JOIN accounts a ON a.id = t.account_id WHERE a.currency_code = c.code),
	  (SELECT COUNT(*) FROM scheduled_payments p WHERE p.currency_code = c.code)
	  + (SELECT COUNT(*) FROM transactions t WHERE t.charged_currency = c.code)
	FROM currencies c`

func scanCurrency(sc interface{ Scan(...any) error }) (Currency, error) {
	var c Currency
	err := sc.Scan(&c.Code, &c.Name, &c.MinorUnit, &c.Accounts, &c.Budgets, &c.Scheduled, &c.Transactions, &c.Charges)
	return c, err
}

func (s *Store) ListCurrencies() ([]Currency, error) {
	rows, err := s.DB.Query(currencySelect + ` ORDER BY c.code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Currency{}
	for rows.Next() {
		c, err := scanCurrency(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) getCurrency(code string) (Currency, error) {
	c, err := scanCurrency(s.DB.QueryRow(currencySelect+` WHERE c.code = ?`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// normalizeCurrency validates name and decimals; code is checked by the caller (create only).
func normalizeCurrency(in CurrencyInput) (name string, unit int, err error) {
	name = strings.TrimSpace(in.Name)
	switch {
	case name == "" || len(name) > 60:
		return "", 0, fmt.Errorf("%w: name required (max 60 chars)", ErrInvalid)
	case in.MinorUnit == nil || *in.MinorUnit < 0 || *in.MinorUnit > 4:
		return "", 0, fmt.Errorf("%w: minor_unit must be between 0 and 4", ErrInvalid)
	}
	return name, *in.MinorUnit, nil
}

func (s *Store) CreateCurrency(in CurrencyInput) (Currency, error) {
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if !currencyCodeRe.MatchString(code) {
		return Currency{}, fmt.Errorf("%w: code must be 3 letters (ISO 4217)", ErrInvalid)
	}
	name, unit, err := normalizeCurrency(in)
	if err != nil {
		return Currency{}, err
	}
	if _, err := s.getCurrency(code); err == nil {
		return Currency{}, fmt.Errorf("%w: currency %s already exists", ErrConflict, code)
	} else if !errors.Is(err, ErrNotFound) {
		return Currency{}, err
	}
	if _, err := s.DB.Exec(`INSERT INTO currencies (code, name, minor_unit) VALUES (?,?,?)`, code, name, unit); err != nil {
		return Currency{}, err
	}
	return s.getCurrency(code)
}

// UpdateCurrency: the code never changes. Decimals can only change while no
// account or budget uses the currency, since stored amounts are minor units
// and would silently change value.
func (s *Store) UpdateCurrency(code string, in CurrencyInput) (Currency, error) {
	cur, err := s.getCurrency(code)
	if err != nil {
		return cur, err
	}
	name, unit, err := normalizeCurrency(in)
	if err != nil {
		return Currency{}, err
	}
	if unit != cur.MinorUnit && cur.Accounts+cur.Budgets+cur.Charges > 0 {
		return Currency{}, fmt.Errorf("%w: cannot change decimals: used by %d accounts, %d budgets and %d payments/movements billed in it",
			ErrConflict, cur.Accounts, cur.Budgets, cur.Charges)
	}
	if _, err := s.DB.Exec(`UPDATE currencies SET name = ?, minor_unit = ? WHERE code = ?`, name, unit, code); err != nil {
		return Currency{}, err
	}
	return s.getCurrency(code)
}

// DeleteCurrency refuses while any account or budget references it.
func (s *Store) DeleteCurrency(code string) error {
	cur, err := s.getCurrency(code)
	if err != nil {
		return err
	}
	if cur.Accounts+cur.Budgets+cur.Charges > 0 {
		return fmt.Errorf("%w: currency %s is used by %d accounts, %d budgets and %d payments/movements billed in it",
			ErrConflict, code, cur.Accounts, cur.Budgets, cur.Charges)
	}
	if set, err := s.GetSettings(); err == nil && set.DisplayCurrency == code {
		return fmt.Errorf("%w: %s is the display currency; choose another in Propiedades first", ErrConflict, code)
	}
	// stored exchange rates are reference data: they go with the currency
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM exchange_rates WHERE from_code = ? OR to_code = ?`, code, code); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM currencies WHERE code = ?`, code); err != nil {
		return err
	}
	return tx.Commit()
}
