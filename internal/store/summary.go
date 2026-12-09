package store

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/alexlm78/compte/internal/money"
)

// ---------- app settings ----------

type Settings struct {
	DisplayCurrency string `json:"display_currency"`
	// Refresh the official rates once a day in the background (opt-in per source).
	AutoRatesBanguat bool `json:"auto_rates_banguat"`
	AutoRatesECB     bool `json:"auto_rates_ecb"`
}

// SettingsInput is a partial update: omitted (nil/empty) fields keep their value.
type SettingsInput struct {
	DisplayCurrency  string `json:"display_currency"`
	AutoRatesBanguat *bool  `json:"auto_rates_banguat"`
	AutoRatesECB     *bool  `json:"auto_rates_ecb"`
}

func (s *Store) setting(key string) (string, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&v)
	return v, err
}

func (s *Store) putSetting(key, value string) error {
	_, err := s.DB.Exec(`INSERT INTO app_settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) GetSettings() (Settings, error) {
	var out Settings
	var err error
	if out.DisplayCurrency, err = s.setting("display_currency"); err != nil {
		return out, err
	}
	bg, err := s.setting("auto_rates_banguat")
	if err != nil {
		return out, err
	}
	eb, err := s.setting("auto_rates_ecb")
	if err != nil {
		return out, err
	}
	out.AutoRatesBanguat, out.AutoRatesECB = bg == "1", eb == "1"
	return out, nil
}

func (s *Store) SetSettings(in SettingsInput) (Settings, error) {
	if strings.TrimSpace(in.DisplayCurrency) != "" {
		code := strings.ToUpper(strings.TrimSpace(in.DisplayCurrency))
		if _, err := s.getCurrency(code); err != nil {
			if errors.Is(err, ErrNotFound) {
				return Settings{}, fmt.Errorf("%w: unknown currency %q", ErrInvalid, in.DisplayCurrency)
			}
			return Settings{}, err
		}
		if err := s.putSetting("display_currency", code); err != nil {
			return Settings{}, err
		}
	}
	for key, v := range map[string]*bool{"auto_rates_banguat": in.AutoRatesBanguat, "auto_rates_ecb": in.AutoRatesECB} {
		if v == nil {
			continue
		}
		val := "0"
		if *v {
			val = "1"
		}
		if err := s.putSetting(key, val); err != nil {
			return Settings{}, err
		}
	}
	return s.GetSettings()
}

// AutoRatesDue lists the sources ("banguat", "ecb") that are enabled and have not
// refreshed successfully on day (YYYY-MM-DD).
func (s *Store) AutoRatesDue(day string) ([]string, error) {
	set, err := s.GetSettings()
	if err != nil {
		return nil, err
	}
	var due []string
	for src, on := range map[string]bool{"banguat": set.AutoRatesBanguat, "ecb": set.AutoRatesECB} {
		if !on {
			continue
		}
		last, err := s.setting("last_auto_rates_" + src)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if last != day {
			due = append(due, src)
		}
	}
	sort.Strings(due)
	return due, nil
}

// MarkAutoRates records that source refreshed successfully on day.
func (s *Store) MarkAutoRates(source, day string) error {
	return s.putSetting("last_auto_rates_"+source, day)
}

// SaveRateIfNew saves the rate unless the newest stored rate for the same pair already has
// the same value and date (the ECB and Banguat repeat their last value on weekends).
func (s *Store) SaveRateIfNew(in RateInput) (rate ExchangeRate, saved bool, err error) {
	e8, err := money.ParseRate(in.Rate)
	if err != nil {
		return ExchangeRate{}, false, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	from, to := strings.ToUpper(strings.TrimSpace(in.From)), strings.ToUpper(strings.TrimSpace(in.To))
	last, scanErr := scanRate(s.DB.QueryRow(`SELECT `+rateCols+` FROM exchange_rates
		WHERE from_code = ? AND to_code = ? ORDER BY rate_date DESC, id DESC LIMIT 1`, from, to))
	if scanErr == nil && last.RateE8 == e8 && last.Date == in.Date {
		return last, false, nil
	}
	if scanErr != nil && !errors.Is(scanErr, sql.ErrNoRows) {
		return ExchangeRate{}, false, scanErr
	}
	rate, err = s.SaveRate(in)
	return rate, err == nil, err
}

// ---------- converted totals ----------

// SummaryAccount: ConvertedMinor is nil when no rate path to the display currency exists.
type SummaryAccount struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	CurrencyCode   string `json:"currency_code"`
	BalanceMinor   int64  `json:"balance_minor"`
	ConvertedMinor *int64 `json:"converted_minor"`
	Via            string `json:"via,omitempty"` // "" same currency or direct rate; otherwise the pivot currency
}

type Summary struct {
	Currency   string           `json:"currency"`
	TotalMinor int64            `json:"total_minor"` // sum of the accounts that could be converted
	Accounts   []SummaryAccount `json:"accounts"`
	Missing    []string         `json:"missing"` // currencies with no rate path; their accounts are left out of the total
}

// converter turns amounts into the display currency using the stored rate history
// (newest per pair; the inverse is derived). With no direct pair, one intermediate
// currency is tried (EUR→USD→GTQ). Build one per request.
type converter struct {
	db     queryExecer
	target string
	units  map[string]int
	pivots []string
}

func (s *Store) newConverter() (*converter, error) {
	set, err := s.GetSettings()
	if err != nil {
		return nil, err
	}
	currencies, err := s.ListCurrencies()
	if err != nil {
		return nil, err
	}
	c := &converter{db: s.DB, target: set.DisplayCurrency, units: map[string]int{}}
	for _, cur := range currencies {
		c.units[cur.Code] = cur.MinorUnit
		c.pivots = append(c.pivots, cur.Code)
	}
	// USD first as the natural pivot (Banguat publishes against it), then alphabetical.
	sort.SliceStable(c.pivots, func(i, j int) bool {
		if (c.pivots[i] == "USD") != (c.pivots[j] == "USD") {
			return c.pivots[i] == "USD"
		}
		return c.pivots[i] < c.pivots[j]
	})
	return c, nil
}

func (c *converter) hop(amount int64, from, to string) (int64, bool, error) {
	r, inverse, err := latestRate(c.db, from, to)
	if errors.Is(err, ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return money.Convert(amount, c.units[from], c.units[to], r.RateE8, inverse), true, nil
}

// toDisplay converts amount (in currency from) to the display currency.
// ok is false when no rate path exists. via names the intermediate currency, if one was used.
func (c *converter) toDisplay(amount int64, from string) (minor int64, via string, ok bool, err error) {
	if from == c.target {
		return amount, "", true, nil
	}
	if minor, ok, err = c.hop(amount, from, c.target); err != nil || ok {
		return minor, "", ok, err
	}
	for _, pivot := range c.pivots {
		if pivot == from || pivot == c.target {
			continue
		}
		first, ok1, err := c.hop(amount, from, pivot)
		if err != nil {
			return 0, "", false, err
		}
		if !ok1 {
			continue
		}
		second, ok2, err := c.hop(first, pivot, c.target)
		if err != nil {
			return 0, "", false, err
		}
		if ok2 {
			return second, pivot, true, nil
		}
	}
	return 0, "", false, nil
}

// AmountDisplay is one amount shown in the display currency. It is omitted when the
// amount is already in that currency or no rate path exists.
type AmountDisplay struct {
	Currency string `json:"currency"`
	Minor    int64  `json:"minor"`
	Via      string `json:"via,omitempty"`
}

// display returns nil when from is the display currency or has no rate path.
func (c *converter) display(amount int64, from string) (*AmountDisplay, error) {
	if from == c.target {
		return nil, nil
	}
	m, via, ok, err := c.toDisplay(amount, from)
	if err != nil || !ok {
		return nil, err
	}
	return &AmountDisplay{Currency: c.target, Minor: m, Via: via}, nil
}

// Summary converts every active account balance to the display currency.
func (s *Store) Summary() (Summary, error) {
	conv, err := s.newConverter()
	if err != nil {
		return Summary{}, err
	}
	accounts, err := s.ListAccounts()
	if err != nil {
		return Summary{}, err
	}
	out := Summary{Currency: conv.target, Accounts: []SummaryAccount{}, Missing: []string{}}
	missing := map[string]bool{}
	for _, a := range accounts {
		row := SummaryAccount{ID: a.ID, Name: a.Name, CurrencyCode: a.CurrencyCode, BalanceMinor: a.BalanceMinor}
		m, via, ok, err := conv.toDisplay(a.BalanceMinor, a.CurrencyCode)
		if err != nil {
			return out, err
		}
		if ok {
			row.ConvertedMinor, row.Via = &m, via
			out.TotalMinor += m
		} else {
			missing[a.CurrencyCode] = true
		}
		out.Accounts = append(out.Accounts, row)
	}
	for c := range missing {
		out.Missing = append(out.Missing, c)
	}
	sort.Strings(out.Missing)
	return out, nil
}

// ---------- period income/expense totals ----------

// CurrencyFlow is the income and expense of one account currency in a period.
type CurrencyFlow struct {
	CurrencyCode string `json:"currency_code"`
	IncomeMinor  int64  `json:"income_minor"`
	ExpenseMinor int64  `json:"expense_minor"` // expenses and payments
}

// PeriodTotals: income and expenses in [from, to] converted to the display currency.
// Transfers between accounts are not income or expense and are left out. Each currency
// is summed first and converted once, so rounding happens once per currency.
// Currencies with no rate path are left out of the totals and listed in Missing.
type PeriodTotals struct {
	From         string         `json:"from"`
	To           string         `json:"to"`
	Currency     string         `json:"currency"`
	IncomeMinor  int64          `json:"income_minor"`
	ExpenseMinor int64          `json:"expense_minor"`
	NetMinor     int64          `json:"net_minor"`
	ByCurrency   []CurrencyFlow `json:"by_currency"`
	Missing      []string       `json:"missing"`
}

func (s *Store) PeriodTotals(from, to string) (PeriodTotals, error) {
	f, err1 := time.Parse(DateLayout, from)
	t, err2 := time.Parse(DateLayout, to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return PeriodTotals{}, fmt.Errorf("%w: from/to must be YYYY-MM-DD with from <= to", ErrInvalid)
	}
	rows, err := s.DB.Query(`
		SELECT a.currency_code,
		       COALESCE(SUM(CASE WHEN t.kind = 'income' THEN t.amount_minor END), 0),
		       COALESCE(SUM(CASE WHEN t.kind <> 'income' THEN t.amount_minor END), 0)
		FROM transactions t JOIN accounts a ON a.id = t.account_id
		WHERE t.occurred_on BETWEEN ? AND ? AND t.transfer_group IS NULL
		GROUP BY a.currency_code ORDER BY a.currency_code`, from, to)
	if err != nil {
		return PeriodTotals{}, err
	}
	flows := []CurrencyFlow{}
	for rows.Next() {
		var fl CurrencyFlow
		if err := rows.Scan(&fl.CurrencyCode, &fl.IncomeMinor, &fl.ExpenseMinor); err != nil {
			rows.Close()
			return PeriodTotals{}, err
		}
		flows = append(flows, fl)
	}
	rows.Close() // single connection: free it before the converter queries
	if err := rows.Err(); err != nil {
		return PeriodTotals{}, err
	}
	conv, err := s.newConverter()
	if err != nil {
		return PeriodTotals{}, err
	}
	out := PeriodTotals{From: from, To: to, Currency: conv.target, ByCurrency: flows, Missing: []string{}}
	for _, fl := range flows {
		inc, _, ok1, err := conv.toDisplay(fl.IncomeMinor, fl.CurrencyCode)
		if err != nil {
			return out, err
		}
		exp, _, ok2, err := conv.toDisplay(fl.ExpenseMinor, fl.CurrencyCode)
		if err != nil {
			return out, err
		}
		if !ok1 || !ok2 {
			out.Missing = append(out.Missing, fl.CurrencyCode)
			continue
		}
		out.IncomeMinor += inc
		out.ExpenseMinor += exp
	}
	out.NetMinor = out.IncomeMinor - out.ExpenseMinor
	return out, nil
}
