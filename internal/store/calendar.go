package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/alexlm78/compte/internal/money"
)

// ---------- transfers ----------

type Transfer struct {
	FromAccountID int64  `json:"from_account_id"`
	ToAccountID   int64  `json:"to_account_id"`
	AmountMinor   int64  `json:"amount_minor"`
	Description   string `json:"description"`
	OccurredOn    string `json:"occurred_on"`
	Group         string `json:"transfer_group,omitempty"`

	// Cross-currency only. In: Rate (units of destination per 1 source, optional:
	// the latest stored rate is used when empty) and RateSource (manual|banguat).
	// Out: the rate actually applied and the amount received (destination minor units).
	Rate          string `json:"rate,omitempty"`
	RateSource    string `json:"rate_source,omitempty"`
	ToAmountMinor int64  `json:"to_amount_minor,omitempty"`
}

// CreateTransfer moves money between two accounts of the same currency as two
// linked transactions (expense leg out, income leg in), atomically.
func (s *Store) CreateTransfer(t Transfer) (Transfer, error) {
	if t.FromAccountID == t.ToAccountID {
		return t, fmt.Errorf("%w: source and destination accounts must differ", ErrInvalid)
	}
	if t.AmountMinor <= 0 {
		return t, fmt.Errorf("%w: amount_minor must be > 0", ErrInvalid)
	}
	var fromCur, toCur string
	var fromUnit, toUnit int
	err := s.DB.QueryRow(`SELECT f.currency_code, fc.minor_unit, d.currency_code, dc.minor_unit
		FROM accounts f JOIN currencies fc ON fc.code = f.currency_code,
		     accounts d JOIN currencies dc ON dc.code = d.currency_code
		WHERE f.id = ? AND d.id = ? AND f.archived = 0 AND d.archived = 0`,
		t.FromAccountID, t.ToAccountID).Scan(&fromCur, &fromUnit, &toCur, &toUnit)
	if err != nil {
		return t, fmt.Errorf("%w: unknown account", ErrInvalid)
	}
	if t.OccurredOn == "" {
		t.OccurredOn = time.Now().Format(DateLayout)
	}
	if !validDate(t.OccurredOn) {
		return t, fmt.Errorf("%w: occurred_on must be YYYY-MM-DD", ErrInvalid)
	}

	t.ToAmountMinor = t.AmountMinor
	var newRate *RateInput // a rate typed or fetched by the user is kept in the history
	if fromCur != toCur {
		var rateE8 int64
		inverse := false
		if strings.TrimSpace(t.Rate) != "" {
			if rateE8, err = money.ParseRate(t.Rate); err != nil {
				return t, fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			if t.RateSource == "" {
				t.RateSource = "manual"
			}
			if !validSource(t.RateSource) {
				return t, fmt.Errorf("%w: rate_source must be manual, banguat or ecb", ErrInvalid)
			}
			newRate = &RateInput{From: fromCur, To: toCur, Rate: t.Rate, Source: t.RateSource, Date: t.OccurredOn}
		} else {
			stored, inv, err := latestRate(s.DB, fromCur, toCur)
			if errors.Is(err, ErrNotFound) {
				return t, fmt.Errorf("%w: no exchange rate for %s → %s; provide rate", ErrInvalid, fromCur, toCur)
			}
			if err != nil {
				return t, err
			}
			rateE8, inverse, t.RateSource = stored.RateE8, inv, stored.Source
		}
		t.ToAmountMinor = money.Convert(t.AmountMinor, fromUnit, toUnit, rateE8, inverse)
		if t.ToAmountMinor <= 0 {
			return t, fmt.Errorf("%w: amount is too small to convert to %s", ErrInvalid, toCur)
		}
		shown := rateE8
		if inverse { // report as "to per from" regardless of the stored direction
			shown = (money.RateScale*money.RateScale + rateE8/2) / rateE8
		}
		t.Rate = money.FormatRate(shown)
	} else {
		t.Rate, t.RateSource = "", ""
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return t, err
	}
	t.Group = hex.EncodeToString(b)
	desc := t.Description
	if desc == "" {
		desc = "Transferencia"
		if t.Rate != "" {
			desc = fmt.Sprintf("Transferencia %s→%s @ %s", fromCur, toCur, t.Rate)
		}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return t, err
	}
	defer tx.Rollback()
	for _, leg := range []struct {
		acc    int64
		kind   string
		amount int64
	}{{t.FromAccountID, "expense", t.AmountMinor}, {t.ToAccountID, "income", t.ToAmountMinor}} {
		if _, err := tx.Exec(`INSERT INTO transactions
			(account_id, kind, amount_minor, description, occurred_on, transfer_group)
			VALUES (?,?,?,?,?,?)`, leg.acc, leg.kind, leg.amount, desc, t.OccurredOn, t.Group); err != nil {
			return t, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	if newRate != nil {
		if _, err := saveRate(tx, *newRate); err != nil {
			return t, err
		}
	}
	return t, tx.Commit()
}

// ---------- kind colors ----------

type KindColor struct {
	Kind  string `json:"kind"`
	Color string `json:"color"`
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Store) ListKindColors() ([]KindColor, error) {
	rows, err := s.DB.Query(`SELECT kind, color FROM kind_colors
		ORDER BY CASE kind WHEN 'payment' THEN 1 WHEN 'expense' THEN 2 WHEN 'income' THEN 3 ELSE 4 END`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KindColor{}
	for rows.Next() {
		var k KindColor
		if err := rows.Scan(&k.Kind, &k.Color); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) SetKindColor(kind, color string) (KindColor, error) {
	if !hexColor.MatchString(color) {
		return KindColor{}, fmt.Errorf("%w: color must look like #RRGGBB", ErrInvalid)
	}
	res, err := s.DB.Exec(`UPDATE kind_colors SET color = ? WHERE kind = ?`, color, kind)
	if err != nil {
		return KindColor{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return KindColor{}, ErrNotFound
	}
	return KindColor{Kind: kind, Color: color}, nil
}

// ---------- calendar ----------

// CalendarEvent is one dot on the calendar: something done or due.
type CalendarEvent struct {
	Date         string `json:"date"`
	Type         string `json:"type"`   // payment | expense | income | transfer
	Status       string `json:"status"` // done | scheduled | overdue
	Title        string `json:"title"`
	AmountMinor  int64  `json:"amount_minor"`
	CurrencyCode string `json:"currency_code"`
	AccountID    int64  `json:"account_id"`
	TxID         *int64 `json:"transaction_id,omitempty"`
	PaymentID    *int64 `json:"scheduled_payment_id,omitempty"`
	// Amount in the display currency; omitted when already in it or no rate path exists.
	Display *AmountDisplay `json:"display,omitempty"`
}

const maxCalendarDays = 70

// Calendar returns completed transactions in [from, to] plus the scheduled
// payment occurrences due in that range (recurring ones are projected).
// Unpaid occurrences before today are marked "overdue".
func (s *Store) Calendar(from, to string, today time.Time) ([]CalendarEvent, error) {
	f, err1 := time.Parse(DateLayout, from)
	t, err2 := time.Parse(DateLayout, to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return nil, fmt.Errorf("%w: from/to must be YYYY-MM-DD with from <= to", ErrInvalid)
	}
	if t.Sub(f) > maxCalendarDays*24*time.Hour {
		return nil, fmt.Errorf("%w: range too large (max %d days)", ErrInvalid, maxCalendarDays)
	}

	// A transfer appears once (its outgoing leg).
	rows, err := s.DB.Query(`
		SELECT t.occurred_on, CASE WHEN t.transfer_group IS NOT NULL THEN 'transfer' ELSE t.kind END,
		       COALESCE(NULLIF(t.description, ''), t.kind), t.amount_minor, a.currency_code, a.id, t.id
		FROM transactions t JOIN accounts a ON a.id = t.account_id
		WHERE t.occurred_on BETWEEN ? AND ? AND (t.transfer_group IS NULL OR t.kind = 'expense')
		ORDER BY t.occurred_on, t.id`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CalendarEvent{}
	for rows.Next() {
		e := CalendarEvent{Status: "done"}
		var id int64
		if err := rows.Scan(&e.Date, &e.Type, &e.Title, &e.AmountMinor, &e.CurrencyCode, &e.AccountID, &id); err != nil {
			return nil, err
		}
		e.TxID = &id
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pays, err := s.ListScheduledPayments()
	if err != nil {
		return nil, err
	}
	todayStr := today.Format(DateLayout)
	for _, p := range pays {
		due, active := p.NextDueOn, true
		for i := 0; active && i < 400 && due <= to; i++ {
			if due >= from {
				status := "scheduled"
				if due < todayStr {
					status = "overdue"
				}
				pid := p.ID
				out = append(out, CalendarEvent{Date: due, Type: "payment", Status: status, Title: p.Name,
					AmountMinor: p.AmountMinor, CurrencyCode: p.CurrencyCode, AccountID: p.AccountID, PaymentID: &pid})
			}
			due, active = NextDue(due, p.Frequency)
		}
	}
	conv, err := s.newConverter()
	if err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Display, err = conv.display(out[i].AmountMinor, out[i].CurrencyCode); err != nil {
			return nil, err
		}
	}
	return out, nil
}
