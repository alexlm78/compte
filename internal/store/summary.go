package store

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/alexlm78/compte/internal/money"
)

// ---------- app settings ----------

type Settings struct {
	DisplayCurrency string `json:"display_currency"`
}

func (s *Store) GetSettings() (Settings, error) {
	var out Settings
	err := s.DB.QueryRow(`SELECT value FROM app_settings WHERE key = 'display_currency'`).Scan(&out.DisplayCurrency)
	if err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) SetSettings(in Settings) (Settings, error) {
	code := strings.ToUpper(strings.TrimSpace(in.DisplayCurrency))
	if _, err := s.getCurrency(code); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Settings{}, fmt.Errorf("%w: unknown currency %q", ErrInvalid, in.DisplayCurrency)
		}
		return Settings{}, err
	}
	if _, err := s.DB.Exec(`INSERT INTO app_settings (key, value) VALUES ('display_currency', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, code); err != nil {
		return Settings{}, err
	}
	return Settings{DisplayCurrency: code}, nil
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
