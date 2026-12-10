package store

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alexlm78/compte/internal/money"
)

// ExportTransactions returns CSV rows (header first) for the movements in [from, to]
// (both optional, YYYY-MM-DD). Amounts are decimal and signed from the account's point
// of view: expenses and payments negative, income positive. A movement billed in another
// currency also carries the original amount ("charged_*"). Oldest first, so the file
// reads like a statement.
func (s *Store) ExportTransactions(accountID int64, from, to string) ([][]string, error) {
	if from != "" && !validDate(from) || to != "" && !validDate(to) {
		return nil, fmt.Errorf("%w: from/to must be YYYY-MM-DD", ErrInvalid)
	}
	rows, err := s.DB.Query(`
		SELECT t.occurred_on, a.name, a.currency_code, c.minor_unit,
		       CASE WHEN t.transfer_group IS NOT NULL THEN 'transfer' ELSE t.kind END,
		       t.kind, t.amount_minor, t.description,
		       COALESCE(cat.name, ''), COALESCE(b.name, ''),
		       t.charged_currency, t.charged_minor, cc.minor_unit, t.transfer_group
		FROM transactions t
		JOIN accounts a ON a.id = t.account_id
		JOIN currencies c ON c.code = a.currency_code
		LEFT JOIN categories cat ON cat.id = t.category_id
		LEFT JOIN budgets b ON b.id = t.budget_id
		LEFT JOIN currencies cc ON cc.code = t.charged_currency
		WHERE (? = 0 OR t.account_id = ?) AND (? = '' OR t.occurred_on >= ?) AND (? = '' OR t.occurred_on <= ?)
		ORDER BY t.occurred_on, t.id`,
		accountID, accountID, from, from, to, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][]string{{"date", "account", "currency", "type", "amount", "description", "category", "budget",
		"charged_currency", "charged_amount", "transfer_group"}}
	for rows.Next() {
		var date, acc, cur, typ, kind, desc, cat, budget string
		var unit int
		var amount int64
		var chCur, group *string
		var chMinor *int64
		var chUnit *int
		if err := rows.Scan(&date, &acc, &cur, &unit, &typ, &kind, &amount, &desc, &cat, &budget,
			&chCur, &chMinor, &chUnit, &group); err != nil {
			return nil, err
		}
		if kind != "income" {
			amount = -amount
		}
		charged, chAmount := "", ""
		if chCur != nil && chMinor != nil && chUnit != nil {
			v := *chMinor
			if kind != "income" {
				v = -v
			}
			charged, chAmount = *chCur, money.Format(v, *chUnit)
		}
		g := ""
		if group != nil {
			g = *group
		}
		out = append(out, []string{date, SafeCell(acc), cur, typ, money.Format(amount, unit), SafeCell(desc), SafeCell(cat), SafeCell(budget), charged, chAmount, g})
	}
	return out, rows.Err()
}

// ExportAccounts returns CSV rows (header first) with each account's current balance
// in its own currency, plus the balance converted to the display currency when a rate
// path exists (empty otherwise).
func (s *Store) ExportAccounts() ([][]string, error) {
	accounts, err := s.ListAllAccounts()
	if err != nil {
		return nil, err
	}
	conv, err := s.newConverter()
	if err != nil {
		return nil, err
	}
	out := [][]string{{"account", "type", "currency", "balance", "archived", "display_currency", "balance_in_display_currency"}}
	for _, a := range accounts {
		unit := conv.units[a.CurrencyCode]
		minor, _, ok, err := conv.toDisplay(a.BalanceMinor, a.CurrencyCode)
		if err != nil {
			return nil, err
		}
		shown := ""
		if ok {
			shown = money.Format(minor, conv.units[conv.target])
		}
		out = append(out, []string{SafeCell(a.Name), a.Kind, a.CurrencyCode, money.Format(a.BalanceMinor, unit),
			strconv.FormatBool(a.Archived), conv.target, shown})
	}
	return out, nil
}

// SafeCell neutralizes spreadsheet formula injection: a text cell starting with = + - @
// (or a tab/CR) is prefixed with a single quote so Excel/Sheets show it as text.
// Numeric columns are written by the caller untouched.
func SafeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
