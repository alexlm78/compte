package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ---------- categories ----------

type Category struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *Store) ListCategories() ([]Category, error) {
	rows, err := s.DB.Query(`SELECT id, name FROM categories ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateCategory(c Category) (Category, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 60 {
		return c, fmt.Errorf("%w: name required (max 60 chars)", ErrInvalid)
	}
	// The table's UNIQUE is case-sensitive; enforce case-insensitive uniqueness here.
	var exists int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM categories WHERE name = ? COLLATE NOCASE`, c.Name).Scan(&exists); err != nil {
		return c, err
	}
	if exists > 0 {
		return c, fmt.Errorf("%w: category %q already exists", ErrInvalid, c.Name)
	}
	res, err := s.DB.Exec(`INSERT INTO categories (name) VALUES (?)`, c.Name)
	if err != nil {
		return c, fmt.Errorf("%w: category %q already exists", ErrInvalid, c.Name)
	}
	c.ID, _ = res.LastInsertId()
	return c, nil
}

// DeleteCategory refuses to delete a category that is still referenced.
func (s *Store) DeleteCategory(id int64) error {
	var used int
	if err := s.DB.QueryRow(`
		SELECT (SELECT COUNT(*) FROM transactions WHERE category_id = ?)
		     + (SELECT COUNT(*) FROM budgets WHERE category_id = ?)
		     + (SELECT COUNT(*) FROM scheduled_payments WHERE category_id = ?)`, id, id, id).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return fmt.Errorf("%w: category is in use (%d references)", ErrInvalid, used)
	}
	res, err := s.DB.Exec(`DELETE FROM categories WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- budgets ----------

type Budget struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	CategoryID   *int64 `json:"category_id,omitempty"`
	CurrencyCode string `json:"currency_code"`
	LimitMinor   int64  `json:"limit_minor"`
	PeriodStart  string `json:"period_start"`
	PeriodEnd    string `json:"period_end"`
}

type BudgetStatus struct {
	Budget
	CategoryName *string `json:"category_name,omitempty"`
	SpentMinor   int64   `json:"spent_minor"`
	RemainingMin int64   `json:"remaining_minor"`
	Over         bool    `json:"over"`
	// Display: the same figures in the display currency. Omitted when the budget is
	// already in that currency or no exchange rate path exists.
	Display *BudgetDisplay `json:"display,omitempty"`
}

type BudgetDisplay struct {
	Currency       string `json:"currency"`
	LimitMinor     int64  `json:"limit_minor"`
	SpentMinor     int64  `json:"spent_minor"`
	RemainingMinor int64  `json:"remaining_minor"`
	Via            string `json:"via,omitempty"`
}

// validateBudget normalizes and checks the fields shared by create and update.
func validateBudget(b *Budget) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || b.CurrencyCode == "" {
		return fmt.Errorf("%w: name and currency_code required", ErrInvalid)
	}
	if b.LimitMinor < 0 {
		return fmt.Errorf("%w: limit_minor must be >= 0", ErrInvalid)
	}
	start, err1 := time.Parse(DateLayout, b.PeriodStart)
	end, err2 := time.Parse(DateLayout, b.PeriodEnd)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("%w: period_start and period_end must be YYYY-MM-DD", ErrInvalid)
	}
	if end.Before(start) {
		return fmt.Errorf("%w: period_end must not be before period_start", ErrInvalid)
	}
	return nil
}

// UpdateBudget replaces a budget's fields. The currency can't change while
// transactions are linked, since they must share the budget's currency.
func (s *Store) UpdateBudget(id int64, b Budget) (Budget, error) {
	if err := validateBudget(&b); err != nil {
		return b, err
	}
	var curCur string
	if err := s.DB.QueryRow(`SELECT currency_code FROM budgets WHERE id = ?`, id).Scan(&curCur); err != nil {
		return b, ErrNotFound
	}
	if curCur != b.CurrencyCode {
		var linked int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM transactions WHERE budget_id = ?`, id).Scan(&linked); err != nil {
			return b, err
		}
		if linked > 0 {
			return b, fmt.Errorf("%w: cannot change currency while %d transactions are linked", ErrInvalid, linked)
		}
	}
	_, err := s.DB.Exec(`UPDATE budgets SET name=?, category_id=?, currency_code=?, limit_minor=?,
		period_start=?, period_end=? WHERE id=?`,
		b.Name, b.CategoryID, b.CurrencyCode, b.LimitMinor, b.PeriodStart, b.PeriodEnd, id)
	if err != nil {
		return b, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	b.ID = id
	return b, nil
}

// UpdateCategory renames a category (case-insensitive unique).
func (s *Store) UpdateCategory(id int64, c Category) (Category, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 60 {
		return c, fmt.Errorf("%w: name required (max 60 chars)", ErrInvalid)
	}
	var other int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM categories WHERE name = ? COLLATE NOCASE AND id <> ?`, c.Name, id).Scan(&other); err != nil {
		return c, err
	}
	if other > 0 {
		return c, fmt.Errorf("%w: category %q already exists", ErrInvalid, c.Name)
	}
	res, err := s.DB.Exec(`UPDATE categories SET name = ? WHERE id = ?`, c.Name, id)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, ErrNotFound
	}
	c.ID = id
	return c, nil
}

func (s *Store) CreateBudget(b Budget) (Budget, error) {
	if err := validateBudget(&b); err != nil {
		return b, err
	}
	res, err := s.DB.Exec(
		`INSERT INTO budgets (name, category_id, currency_code, limit_minor, period_start, period_end)
		 VALUES (?,?,?,?,?,?)`,
		b.Name, b.CategoryID, b.CurrencyCode, b.LimitMinor, b.PeriodStart, b.PeriodEnd)
	if err != nil {
		return b, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	b.ID, _ = res.LastInsertId()
	return b, nil
}

// DeleteBudget unlinks its transactions (budget_id = NULL) and removes it.
func (s *Store) DeleteBudget(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE transactions SET budget_id = NULL WHERE budget_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM budgets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// BudgetStatuses validates spending against each budget: expenses/payments
// linked to the budget (budget_id) inside its period.
func (s *Store) BudgetStatuses() ([]BudgetStatus, error) {
	rows, err := s.DB.Query(`
		SELECT b.id, b.name, b.category_id, c.name, b.currency_code, b.limit_minor,
		       b.period_start, b.period_end, COALESCE(SUM(t.amount_minor), 0)
		FROM budgets b
		LEFT JOIN categories c ON c.id = b.category_id
		LEFT JOIN transactions t ON t.budget_id = b.id
		     AND t.kind IN ('expense','payment') AND t.transfer_group IS NULL
		     AND t.occurred_on BETWEEN b.period_start AND b.period_end
		GROUP BY b.id ORDER BY b.period_start DESC, b.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BudgetStatus{}
	for rows.Next() {
		var b BudgetStatus
		var catName sql.NullString
		if err := rows.Scan(&b.ID, &b.Name, &b.CategoryID, &catName, &b.CurrencyCode, &b.LimitMinor,
			&b.PeriodStart, &b.PeriodEnd, &b.SpentMinor); err != nil {
			return nil, err
		}
		if catName.Valid {
			b.CategoryName = &catName.String
		}
		b.RemainingMin = b.LimitMinor - b.SpentMinor
		b.Over = b.RemainingMin < 0
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // single connection: free it before the converter queries rates
	conv, err := s.newConverter()
	if err != nil {
		return nil, err
	}
	for i := range out {
		b := &out[i]
		limit, err := conv.display(b.LimitMinor, b.CurrencyCode)
		if err != nil {
			return nil, err
		}
		spent, err := conv.display(b.SpentMinor, b.CurrencyCode)
		if err != nil {
			return nil, err
		}
		if limit != nil && spent != nil {
			// remaining = limit - spent after converting, so the three figures add up
			b.Display = &BudgetDisplay{Currency: limit.Currency, LimitMinor: limit.Minor, SpentMinor: spent.Minor,
				RemainingMinor: limit.Minor - spent.Minor, Via: limit.Via}
		}
	}
	return out, nil
}
