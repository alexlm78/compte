package store

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type ScheduledPayment struct {
	ID               int64  `json:"id"`
	AccountID        int64  `json:"account_id"`
	CategoryID       *int64 `json:"category_id,omitempty"`
	Name             string `json:"name"`
	AmountMinor      int64  `json:"amount_minor"`
	Frequency        string `json:"frequency"`
	NextDueOn        string `json:"next_due_on"`
	RemindDaysBefore int    `json:"remind_days_before"`
	Active           bool   `json:"active"`
	// CurrencyCode is the currency amount_minor is billed in. Input: empty means the
	// account's currency. Output: always the effective currency.
	CurrencyCode string `json:"currency_code,omitempty"`
	// Read-only: the account's own currency, and the amount in the display currency
	// (omitted when it is the same currency or no rate path exists).
	AccountCurrency string         `json:"account_currency,omitempty"`
	Display         *AmountDisplay `json:"display,omitempty"`
}

func (s *Store) CreateScheduledPayment(p ScheduledPayment) (ScheduledPayment, error) {
	if p.Frequency == "" {
		p.Frequency = "monthly"
	}
	if err := validateScheduled(&p); err != nil {
		return p, err
	}
	stored, accCur, err := s.chargeCurrencyFor(p.AccountID, p.CurrencyCode)
	if err != nil {
		return p, err
	}
	res, err := s.DB.Exec(
		`INSERT INTO scheduled_payments (account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before, currency_code)
		 VALUES (?,?,?,?,?,?,?,?)`,
		p.AccountID, p.CategoryID, p.Name, p.AmountMinor, p.Frequency, p.NextDueOn, p.RemindDaysBefore, stored)
	if err != nil {
		return p, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	p.ID, _ = res.LastInsertId()
	p.Active = true
	p.AccountCurrency, p.CurrencyCode = accCur, accCur
	if stored != nil {
		p.CurrencyCode = *stored
	}
	return p, nil
}

// chargeCurrencyFor validates the billing currency of a payment against its account.
// stored is nil when it equals the account's currency (or is empty).
func (s *Store) chargeCurrencyFor(accountID int64, code string) (stored *string, accountCurrency string, err error) {
	if err := s.DB.QueryRow(`SELECT currency_code FROM accounts WHERE id = ?`, accountID).Scan(&accountCurrency); err != nil {
		return nil, "", fmt.Errorf("%w: unknown account", ErrInvalid)
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" || code == accountCurrency {
		return nil, accountCurrency, nil
	}
	if _, err := s.getCurrency(code); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, "", fmt.Errorf("%w: unknown currency %q", ErrInvalid, code)
		}
		return nil, "", err
	}
	return &code, accountCurrency, nil
}

func (s *Store) ListScheduledPayments() ([]ScheduledPayment, error) {
	rows, err := s.DB.Query(`
		SELECT p.id, p.account_id, p.category_id, p.name, p.amount_minor, p.frequency, p.next_due_on,
		       p.remind_days_before, p.active, COALESCE(p.currency_code, a.currency_code), a.currency_code
		FROM scheduled_payments p JOIN accounts a ON a.id = p.account_id
		WHERE p.active = 1 ORDER BY p.next_due_on, p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduledPayment{}
	for rows.Next() {
		var p ScheduledPayment
		if err := rows.Scan(&p.ID, &p.AccountID, &p.CategoryID, &p.Name, &p.AmountMinor,
			&p.Frequency, &p.NextDueOn, &p.RemindDaysBefore, &p.Active, &p.CurrencyCode, &p.AccountCurrency); err != nil {
			return nil, err
		}
		out = append(out, p)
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
		if out[i].Display, err = conv.display(out[i].AmountMinor, out[i].CurrencyCode); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ApplyPayment turns the next occurrence of a scheduled payment into a real
// transaction, records the application, and advances (or deactivates) the schedule.
func (s *Store) ApplyPayment(id int64, paidOn string) (Transaction, error) {
	return s.ApplyPaymentWithRate(id, paidOn, "", "")
}

// ApplyPaymentWithRate is ApplyPayment for payments billed in another currency than the
// account's: the account is charged the converted amount, using rate (typed or from
// Banguat) or else the latest stored rate. The original amount is kept on the transaction.
func (s *Store) ApplyPaymentWithRate(id int64, paidOn, rate, rateSource string) (Transaction, error) {
	var p ScheduledPayment
	var billedIn *string
	err := s.DB.QueryRow(`
		SELECT id, account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before, active, currency_code
		FROM scheduled_payments WHERE id = ?`, id).
		Scan(&p.ID, &p.AccountID, &p.CategoryID, &p.Name, &p.AmountMinor,
			&p.Frequency, &p.NextDueOn, &p.RemindDaysBefore, &p.Active, &billedIn)
	if err != nil {
		return Transaction{}, ErrNotFound
	}
	if !p.Active {
		return Transaction{}, fmt.Errorf("%w: payment inactive", ErrInvalid)
	}
	if paidOn == "" {
		paidOn = time.Now().Format(DateLayout)
	}

	// Convert before opening the database transaction (it reads rates).
	pay := Transaction{
		AccountID: p.AccountID, CategoryID: p.CategoryID, Kind: "payment",
		AmountMinor: p.AmountMinor, Description: p.Name, OccurredOn: paidOn,
	}
	var newRate *RateInput
	if billedIn != nil {
		charged := p.AmountMinor
		pay.ChargedCurrency, pay.ChargedMinor, pay.Rate, pay.RateSource = billedIn, &charged, rate, rateSource
		if newRate, err = s.applyCharge(&pay); err != nil {
			return Transaction{}, err
		}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()

	t, err := createTransaction(tx, pay)
	if err != nil {
		return t, err
	}
	if newRate != nil {
		if _, err := saveRate(tx, *newRate); err != nil {
			return t, err
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO payment_applications (scheduled_payment_id, transaction_id, due_on) VALUES (?,?,?)`,
		p.ID, t.ID, p.NextDueOn); err != nil {
		return t, fmt.Errorf("%w: already applied for %s", ErrInvalid, p.NextDueOn)
	}
	next, active := NextDue(p.NextDueOn, p.Frequency)
	if _, err := tx.Exec(`UPDATE scheduled_payments SET next_due_on = ?, active = ? WHERE id = ?`,
		next, active, p.ID); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

// NextDue returns the following due date and whether the schedule stays active.
func NextDue(current, frequency string) (string, bool) {
	d, err := time.Parse(DateLayout, current)
	if err != nil {
		return current, false
	}
	switch frequency {
	case "weekly":
		d = d.AddDate(0, 0, 7)
	case "monthly":
		d = addMonthClamped(d, 1)
	case "yearly":
		d = addMonthClamped(d, 12)
	default: // once
		return current, false
	}
	return d.Format(DateLayout), true
}

// addMonthClamped avoids Jan 31 + 1 month = Mar 3 overflow.
func addMonthClamped(d time.Time, months int) time.Time {
	y, m, day := d.Date()
	target := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(target.Year(), target.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		day = last
	}
	return time.Date(target.Year(), target.Month(), day, 0, 0, 0, 0, time.UTC)
}

// ---------- reminders ----------

type Reminder struct {
	ID        int64  `json:"id"`
	PaymentID int64  `json:"scheduled_payment_id"`
	Name      string `json:"name"`
	DueOn     string `json:"due_on"`
	RemindOn  string `json:"remind_on"`
	// The payment's amount in its billing currency, and in the display currency
	// (omitted when it is the same currency or no rate path exists).
	AmountMinor  int64          `json:"amount_minor"`
	CurrencyCode string         `json:"currency_code"`
	Display      *AmountDisplay `json:"display,omitempty"`
}

// GenerateReminders creates a reminder for each active payment whose reminder
// window has opened. Idempotent: UNIQUE(scheduled_payment_id, due_on).
func (s *Store) GenerateReminders(today time.Time) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT OR IGNORE INTO reminders (scheduled_payment_id, due_on, remind_on)
		SELECT id, next_due_on, date(next_due_on, '-' || remind_days_before || ' days')
		FROM scheduled_payments
		WHERE active = 1 AND date(next_due_on, '-' || remind_days_before || ' days') <= ?`,
		today.Format(DateLayout))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PendingReminders lists undismissed reminders for occurrences not yet paid.
func (s *Store) PendingReminders() ([]Reminder, error) {
	rows, err := s.DB.Query(`
		SELECT r.id, r.scheduled_payment_id, p.name, r.due_on, r.remind_on,
		       p.amount_minor, COALESCE(p.currency_code, a.currency_code)
		FROM reminders r JOIN scheduled_payments p ON p.id = r.scheduled_payment_id
		JOIN accounts a ON a.id = p.account_id
		WHERE r.dismissed_at IS NULL AND p.active = 1 AND r.due_on = p.next_due_on
		  AND NOT EXISTS (SELECT 1 FROM payment_applications a
		                  WHERE a.scheduled_payment_id = r.scheduled_payment_id AND a.due_on = r.due_on)
		ORDER BY r.due_on`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Reminder{}
	for rows.Next() {
		var r Reminder
		if err := rows.Scan(&r.ID, &r.PaymentID, &r.Name, &r.DueOn, &r.RemindOn, &r.AmountMinor, &r.CurrencyCode); err != nil {
			return nil, err
		}
		out = append(out, r)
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
		if out[i].Display, err = conv.display(out[i].AmountMinor, out[i].CurrencyCode); err != nil {
			return nil, err
		}
	}
	return out, nil
}
