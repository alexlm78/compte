package store

import (
	"testing"
	"time"

	"github.com/alexlm78/compte/internal/db"
	"github.com/alexlm78/compte/migrations"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(":memory:", migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d)
}

func TestAccountBalance(t *testing.T) {
	s := newTestStore(t)
	a, err := s.CreateAccount(Account{Name: "Main", CurrencyCode: "USD", OpeningMinor: 10000})
	if err != nil {
		t.Fatal(err)
	}
	s.CreateTransaction(Transaction{AccountID: a.ID, Kind: "expense", AmountMinor: 2500})
	s.CreateTransaction(Transaction{AccountID: a.ID, Kind: "income", AmountMinor: 500})
	accs, _ := s.ListAccounts()
	if len(accs) != 1 || accs[0].BalanceMinor != 8000 {
		t.Fatalf("balance = %+v", accs)
	}
}

func TestApplyPaymentAdvancesSchedule(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "Main", CurrencyCode: "USD"})
	p, err := s.CreateScheduledPayment(ScheduledPayment{
		AccountID: a.ID, Name: "Rent", AmountMinor: 90000, Frequency: "monthly", NextDueOn: "2026-01-31"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyPayment(p.ID, "2026-01-30"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListScheduledPayments()
	if list[0].NextDueOn != "2026-02-28" {
		t.Fatalf("next due = %s, want 2026-02-28", list[0].NextDueOn)
	}
}

func TestRemindersIdempotent(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "Main", CurrencyCode: "USD"})
	s.CreateScheduledPayment(ScheduledPayment{
		AccountID: a.ID, Name: "Netflix", AmountMinor: 1500, Frequency: "monthly", NextDueOn: "2026-03-10"})
	today := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	n1, _ := s.GenerateReminders(today)
	n2, _ := s.GenerateReminders(today)
	if n1 != 1 || n2 != 0 {
		t.Fatalf("n1=%d n2=%d", n1, n2)
	}
	pend, _ := s.PendingReminders()
	if len(pend) != 1 {
		t.Fatalf("pending = %d", len(pend))
	}
}

func TestBudgetOver(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "Main", CurrencyCode: "USD"})
	res, _ := s.DB.Exec(`INSERT INTO budgets (name, currency_code, limit_minor, period_start, period_end)
		VALUES ('Food','USD',5000,'2026-03-01','2026-03-31')`)
	bid, _ := res.LastInsertId()
	s.CreateTransaction(Transaction{AccountID: a.ID, BudgetID: &bid, Kind: "expense", AmountMinor: 6000, OccurredOn: "2026-03-05"})
	bs, _ := s.BudgetStatuses()
	if len(bs) != 1 || !bs[0].Over || bs[0].RemainingMin != -1000 {
		t.Fatalf("budget = %+v", bs)
	}
}
