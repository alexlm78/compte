package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func validDate(s string) bool {
	_, err := time.Parse(DateLayout, s)
	return err == nil
}

// ---------- accounts: update / archive / delete ----------

func (s *Store) getAccount(id int64) (Account, error) {
	all, err := s.ListAllAccounts()
	if err != nil {
		return Account{}, err
	}
	for _, a := range all {
		if a.ID == id {
			return a, nil
		}
	}
	return Account{}, ErrNotFound
}

// UpdateAccount edits an account. The currency is locked once the account has
// movements or scheduled payments, and archiving needs no active scheduled payments.
func (s *Store) UpdateAccount(id int64, in Account) (Account, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || in.CurrencyCode == "" {
		return in, fmt.Errorf("%w: name and currency_code required", ErrInvalid)
	}
	if in.Kind == "" {
		in.Kind = "checking"
	}
	cur, err := s.getAccount(id)
	if err != nil {
		return in, err
	}
	if cur.CurrencyCode != in.CurrencyCode {
		if n := s.countRefs(id); n > 0 {
			return in, fmt.Errorf("%w: cannot change currency: account has %d movements or scheduled payments", ErrInvalid, n)
		}
	}
	if in.Archived && !cur.Archived {
		var active int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM scheduled_payments WHERE account_id = ? AND active = 1`, id).Scan(&active); err != nil {
			return in, err
		}
		if active > 0 {
			return in, fmt.Errorf("%w: account has %d active scheduled payments; remove them first", ErrConflict, active)
		}
	}
	archived := 0
	if in.Archived {
		archived = 1
	}
	if _, err := s.DB.Exec(`UPDATE accounts SET name=?, kind=?, currency_code=?, opening_minor=?, archived=? WHERE id=?`,
		in.Name, in.Kind, in.CurrencyCode, in.OpeningMinor, archived, id); err != nil {
		return in, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return s.getAccount(id)
}

// countRefs counts transactions and scheduled payments (active or not) of an account.
func (s *Store) countRefs(accountID int64) int {
	var n int
	_ = s.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM transactions WHERE account_id = ?)
		+ (SELECT COUNT(*) FROM scheduled_payments WHERE account_id = ?)`, accountID, accountID).Scan(&n)
	return n
}

// DeleteAccount only removes accounts with no history; otherwise it is a conflict
// and the caller should archive instead.
func (s *Store) DeleteAccount(id int64) error {
	if _, err := s.getAccount(id); err != nil {
		return err
	}
	if n := s.countRefs(id); n > 0 {
		return fmt.Errorf("%w: account has %d movements or scheduled payments; archive it instead", ErrConflict, n)
	}
	_, err := s.DB.Exec(`DELETE FROM accounts WHERE id = ?`, id)
	return err
}

// ---------- transactions: update / delete ----------

func (s *Store) getTransaction(id int64) (Transaction, error) {
	var t Transaction
	err := s.DB.QueryRow(`
		SELECT id, account_id, category_id, budget_id, kind, amount_minor, description, occurred_on,
		       transfer_group, CASE WHEN transfer_group IS NOT NULL THEN 'transfer' ELSE kind END,
		       charged_currency, charged_minor
		FROM transactions WHERE id = ?`, id).
		Scan(&t.ID, &t.AccountID, &t.CategoryID, &t.BudgetID, &t.Kind, &t.AmountMinor,
			&t.Description, &t.OccurredOn, &t.TransferGroup, &t.Type, &t.ChargedCurrency, &t.ChargedMinor)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// UpdateTransaction replaces a transaction's fields. Transfer legs are edited as a
// pair: only amount, date and description can change (both legs are updated).
func (s *Store) UpdateTransaction(id int64, in Transaction) (Transaction, error) {
	cur, err := s.getTransaction(id)
	if err != nil {
		return in, err
	}
	// With a billed currency the account-currency amount is computed from charged_minor.
	billed := cur.TransferGroup == nil && wantsCharge(in)
	if in.AmountMinor <= 0 && !billed {
		return in, fmt.Errorf("%w: amount_minor must be > 0", ErrInvalid)
	}
	if in.OccurredOn == "" {
		in.OccurredOn = cur.OccurredOn
	}
	if !validDate(in.OccurredOn) {
		return in, fmt.Errorf("%w: occurred_on must be YYYY-MM-DD", ErrInvalid)
	}

	if cur.TransferGroup != nil {
		if (in.AccountID != 0 && in.AccountID != cur.AccountID) || (in.Kind != "" && in.Kind != cur.Kind) {
			return in, fmt.Errorf("%w: a transfer's accounts can't be changed; delete it and create a new one", ErrInvalid)
		}
		// Same currency: both legs carry the same amount. Different currencies: the
		// amount belongs to this leg only; description and date still apply to both.
		var currencies int
		if err := s.DB.QueryRow(`SELECT COUNT(DISTINCT a.currency_code) FROM transactions t
			JOIN accounts a ON a.id = t.account_id WHERE t.transfer_group = ?`, *cur.TransferGroup).Scan(&currencies); err != nil {
			return in, err
		}
		dbtx, err := s.DB.Begin()
		if err != nil {
			return in, err
		}
		defer dbtx.Rollback()
		amountWhere, amountArg := `transfer_group = ?`, any(*cur.TransferGroup)
		if currencies > 1 {
			amountWhere, amountArg = `id = ?`, id
		}
		if _, err := dbtx.Exec(`UPDATE transactions SET amount_minor = ? WHERE `+amountWhere, in.AmountMinor, amountArg); err != nil {
			return in, err
		}
		if _, err := dbtx.Exec(`UPDATE transactions SET description=?, occurred_on=? WHERE transfer_group=?`,
			in.Description, in.OccurredOn, *cur.TransferGroup); err != nil {
			return in, err
		}
		if err := dbtx.Commit(); err != nil {
			return in, err
		}
		return s.getTransaction(id)
	}

	switch in.Kind {
	case "expense", "income", "payment":
	default:
		return in, fmt.Errorf("%w: kind must be expense, income or payment", ErrInvalid)
	}
	if err := s.checkBudgetCurrency(in.AccountID, in.BudgetID); err != nil {
		return in, err
	}
	// Billed currency: recompute when asked for. Otherwise the original billed amount is
	// kept only while it is still true (same account and same account-currency amount).
	var newRate *RateInput
	switch {
	case billed:
		if newRate, err = s.applyCharge(&in); err != nil {
			return in, err
		}
	case cur.ChargedCurrency != nil && in.AmountMinor == cur.AmountMinor && in.AccountID == cur.AccountID:
		in.ChargedCurrency, in.ChargedMinor = cur.ChargedCurrency, cur.ChargedMinor
	default:
		in.ChargedCurrency, in.ChargedMinor = nil, nil
	}
	dbtx, err := s.DB.Begin()
	if err != nil {
		return in, err
	}
	defer dbtx.Rollback()
	if _, err := dbtx.Exec(`UPDATE transactions SET account_id=?, category_id=?, budget_id=?, kind=?,
		amount_minor=?, description=?, occurred_on=?, charged_currency=?, charged_minor=? WHERE id=?`,
		in.AccountID, in.CategoryID, in.BudgetID, in.Kind, in.AmountMinor, in.Description, in.OccurredOn,
		in.ChargedCurrency, in.ChargedMinor, id); err != nil {
		return in, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if newRate != nil {
		if _, err := saveRate(dbtx, *newRate); err != nil {
			return in, err
		}
	}
	if err := dbtx.Commit(); err != nil {
		return in, err
	}
	return s.getTransaction(id)
}

// DeleteTransaction removes a transaction. Both legs of a transfer go together. If it
// was created by applying a scheduled payment, the application is removed and the
// schedule is rewound to that due date (when it was the latest application).
func (s *Store) DeleteTransaction(id int64) error {
	cur, err := s.getTransaction(id)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if cur.TransferGroup != nil {
		if _, err := tx.Exec(`DELETE FROM transactions WHERE transfer_group = ?`, *cur.TransferGroup); err != nil {
			return err
		}
		return tx.Commit()
	}

	var spID int64
	var due string
	err = tx.QueryRow(`SELECT scheduled_payment_id, due_on FROM payment_applications WHERE transaction_id = ?`, id).Scan(&spID, &due)
	switch {
	case err == nil:
		if _, err := tx.Exec(`DELETE FROM payment_applications WHERE transaction_id = ?`, id); err != nil {
			return err
		}
		var freq, nextDue string
		var active bool
		if err := tx.QueryRow(`SELECT frequency, next_due_on, active FROM scheduled_payments WHERE id = ?`, spID).
			Scan(&freq, &nextDue, &active); err == nil {
			next, _ := NextDue(due, freq)
			latest := (freq == "once" && !active) || (freq != "once" && nextDue == next)
			if latest {
				if _, err := tx.Exec(`UPDATE scheduled_payments SET next_due_on = ?, active = 1 WHERE id = ?`, due, spID); err != nil {
					return err
				}
			}
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if _, err := tx.Exec(`DELETE FROM transactions WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------- scheduled payments: update / delete ----------

func validateScheduled(p *ScheduledPayment) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || p.AmountMinor <= 0 {
		return fmt.Errorf("%w: name and amount_minor (> 0) required", ErrInvalid)
	}
	switch p.Frequency {
	case "once", "weekly", "monthly", "yearly":
	default:
		return fmt.Errorf("%w: frequency must be once, weekly, monthly or yearly", ErrInvalid)
	}
	if !validDate(p.NextDueOn) {
		return fmt.Errorf("%w: next_due_on must be YYYY-MM-DD", ErrInvalid)
	}
	if p.RemindDaysBefore == 0 {
		p.RemindDaysBefore = 3
	}
	if p.RemindDaysBefore < 0 || p.RemindDaysBefore > 60 {
		return fmt.Errorf("%w: remind_days_before must be between 1 and 60", ErrInvalid)
	}
	return nil
}

// UpdateScheduledPayment replaces the editable fields of an active scheduled payment.
func (s *Store) UpdateScheduledPayment(id int64, p ScheduledPayment) (ScheduledPayment, error) {
	if err := validateScheduled(&p); err != nil {
		return p, err
	}
	stored, accCur, err := s.chargeCurrencyFor(p.AccountID, p.CurrencyCode)
	if err != nil {
		return p, err
	}
	res, err := s.DB.Exec(`UPDATE scheduled_payments SET account_id=?, category_id=?, name=?, amount_minor=?,
		frequency=?, next_due_on=?, remind_days_before=?, currency_code=? WHERE id=? AND active=1`,
		p.AccountID, p.CategoryID, p.Name, p.AmountMinor, p.Frequency, p.NextDueOn, p.RemindDaysBefore, stored, id)
	if err != nil {
		return p, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return p, ErrNotFound
	}
	p.ID, p.Active = id, true
	p.AccountCurrency, p.CurrencyCode = accCur, accCur
	if stored != nil {
		p.CurrencyCode = *stored
	}
	return p, nil
}

// DeleteScheduledPayment removes it entirely when it has no payment history;
// otherwise it is deactivated so past applications keep their reference.
func (s *Store) DeleteScheduledPayment(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM scheduled_payments WHERE id = ? AND active = 1`, id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	var applied int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM payment_applications WHERE scheduled_payment_id = ?`, id).Scan(&applied); err != nil {
		return err
	}
	if applied > 0 {
		if _, err := tx.Exec(`UPDATE scheduled_payments SET active = 0 WHERE id = ?`, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`DELETE FROM reminders WHERE scheduled_payment_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM scheduled_payments WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
