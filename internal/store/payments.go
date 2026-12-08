package store

import (
	"fmt"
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
}

func (s *Store) CreateScheduledPayment(p ScheduledPayment) (ScheduledPayment, error) {
	if p.Name == "" || p.AmountMinor <= 0 || p.NextDueOn == "" {
		return p, fmt.Errorf("%w: name, amount_minor, next_due_on required", ErrInvalid)
	}
	if p.RemindDaysBefore == 0 {
		p.RemindDaysBefore = 3
	}
	res, err := s.DB.Exec(
		`INSERT INTO scheduled_payments (account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before)
		 VALUES (?,?,?,?,?,?,?)`,
		p.AccountID, p.CategoryID, p.Name, p.AmountMinor, p.Frequency, p.NextDueOn, p.RemindDaysBefore)
	if err != nil {
		return p, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	p.ID, _ = res.LastInsertId()
	p.Active = true
	return p, nil
}

func (s *Store) ListScheduledPayments() ([]ScheduledPayment, error) {
	rows, err := s.DB.Query(`
		SELECT id, account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before, active
		FROM scheduled_payments WHERE active = 1 ORDER BY next_due_on`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduledPayment{}
	for rows.Next() {
		var p ScheduledPayment
		if err := rows.Scan(&p.ID, &p.AccountID, &p.CategoryID, &p.Name, &p.AmountMinor,
			&p.Frequency, &p.NextDueOn, &p.RemindDaysBefore, &p.Active); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ApplyPayment turns the next occurrence of a scheduled payment into a real
// transaction, records the application, and advances (or deactivates) the schedule.
func (s *Store) ApplyPayment(id int64, paidOn string) (Transaction, error) {
	var p ScheduledPayment
	err := s.DB.QueryRow(`
		SELECT id, account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before, active
		FROM scheduled_payments WHERE id = ?`, id).
		Scan(&p.ID, &p.AccountID, &p.CategoryID, &p.Name, &p.AmountMinor,
			&p.Frequency, &p.NextDueOn, &p.RemindDaysBefore, &p.Active)
	if err != nil {
		return Transaction{}, ErrNotFound
	}
	if !p.Active {
		return Transaction{}, fmt.Errorf("%w: payment inactive", ErrInvalid)
	}
	if paidOn == "" {
		paidOn = time.Now().Format(DateLayout)
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return Transaction{}, err
	}
	defer tx.Rollback()

	t, err := createTransaction(tx, Transaction{
		AccountID: p.AccountID, CategoryID: p.CategoryID, Kind: "payment",
		AmountMinor: p.AmountMinor, Description: p.Name, OccurredOn: paidOn,
	})
	if err != nil {
		return t, err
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
		SELECT r.id, r.scheduled_payment_id, p.name, r.due_on, r.remind_on
		FROM reminders r JOIN scheduled_payments p ON p.id = r.scheduled_payment_id
		WHERE r.dismissed_at IS NULL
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
		if err := rows.Scan(&r.ID, &r.PaymentID, &r.Name, &r.DueOn, &r.RemindOn); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
