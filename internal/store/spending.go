package store

import (
	"fmt"
	"sort"
	"time"
)

// CategorySpending is what one category cost in the period, in the display currency.
// CategoryID is nil for movements without a category.
type CategorySpending struct {
	CategoryID *int64 `json:"category_id"`
	Name       string `json:"name"`
	Minor      int64  `json:"minor"`
	// Original amounts per account currency (only those that could be converted are in Minor).
	ByCurrency []CurrencyAmount `json:"by_currency"`
}

type CurrencyAmount struct {
	CurrencyCode string `json:"currency_code"`
	Minor        int64  `json:"minor"`
}

// Spending: expenses and payments in [from, to] grouped by category, converted to the display
// currency and sorted from the biggest. Transfers and income are not spending. Each
// (category, currency) is summed first and converted once. Currencies with no rate path are
// left out of the amounts and listed in Missing.
type Spending struct {
	From       string             `json:"from"`
	To         string             `json:"to"`
	Currency   string             `json:"currency"`
	TotalMinor int64              `json:"total_minor"`
	Categories []CategorySpending `json:"categories"`
	Missing    []string           `json:"missing"`
}

func (s *Store) SpendingByCategory(from, to string) (Spending, error) {
	f, err1 := time.Parse(DateLayout, from)
	t, err2 := time.Parse(DateLayout, to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return Spending{}, fmt.Errorf("%w: from/to must be YYYY-MM-DD with from <= to", ErrInvalid)
	}
	rows, err := s.DB.Query(`
		SELECT t.category_id, COALESCE(c.name, ''), a.currency_code, SUM(t.amount_minor)
		FROM transactions t
		JOIN accounts a ON a.id = t.account_id
		LEFT JOIN categories c ON c.id = t.category_id
		WHERE t.occurred_on BETWEEN ? AND ? AND t.kind <> 'income' AND t.transfer_group IS NULL
		GROUP BY t.category_id, a.currency_code
		ORDER BY a.currency_code`, from, to)
	if err != nil {
		return Spending{}, err
	}
	type raw struct {
		id    *int64
		name  string
		cur   string
		minor int64
	}
	var all []raw
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.id, &r.name, &r.cur, &r.minor); err != nil {
			rows.Close()
			return Spending{}, err
		}
		all = append(all, r)
	}
	rows.Close() // single connection: free it before the converter queries
	if err := rows.Err(); err != nil {
		return Spending{}, err
	}
	conv, err := s.newConverter()
	if err != nil {
		return Spending{}, err
	}
	out := Spending{From: from, To: to, Currency: conv.target, Categories: []CategorySpending{}, Missing: []string{}}
	byKey := map[int64]*CategorySpending{} // 0 = no category
	missing := map[string]bool{}
	for _, r := range all {
		var key int64
		if r.id != nil {
			key = *r.id
		}
		cat := byKey[key]
		if cat == nil {
			cat = &CategorySpending{CategoryID: r.id, Name: r.name, ByCurrency: []CurrencyAmount{}}
			byKey[key] = cat
		}
		cat.ByCurrency = append(cat.ByCurrency, CurrencyAmount{CurrencyCode: r.cur, Minor: r.minor})
		m, _, ok, err := conv.toDisplay(r.minor, r.cur)
		if err != nil {
			return out, err
		}
		if !ok {
			missing[r.cur] = true
			continue
		}
		cat.Minor += m
		out.TotalMinor += m
	}
	for _, c := range byKey {
		out.Categories = append(out.Categories, *c)
	}
	sort.Slice(out.Categories, func(i, j int) bool {
		a, b := out.Categories[i], out.Categories[j]
		if a.Minor != b.Minor {
			return a.Minor > b.Minor
		}
		return a.Name < b.Name
	})
	for c := range missing {
		out.Missing = append(out.Missing, c)
	}
	sort.Strings(out.Missing)
	return out, nil
}
