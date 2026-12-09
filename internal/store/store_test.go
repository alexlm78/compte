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

func TestTransferKeepsBalancesAndSkipsBudgets(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD", OpeningMinor: 10000})
	b, _ := s.CreateAccount(Account{Name: "B", CurrencyCode: "USD"})
	e, _ := s.CreateAccount(Account{Name: "E", CurrencyCode: "EUR"})

	if _, err := s.CreateTransfer(Transfer{FromAccountID: a.ID, ToAccountID: a.ID, AmountMinor: 1}); err == nil {
		t.Fatal("same account should fail")
	}
	if _, err := s.CreateTransfer(Transfer{FromAccountID: a.ID, ToAccountID: e.ID, AmountMinor: 1}); err == nil {
		t.Fatal("cross-currency should fail")
	}
	if _, err := s.CreateTransfer(Transfer{FromAccountID: a.ID, ToAccountID: b.ID, AmountMinor: 4000, OccurredOn: "2026-03-05"}); err != nil {
		t.Fatal(err)
	}
	bal := map[string]int64{}
	accs, _ := s.ListAccounts()
	for _, x := range accs {
		bal[x.Name] = x.BalanceMinor
	}
	if bal["A"] != 6000 || bal["B"] != 4000 {
		t.Fatalf("balances = %v", bal)
	}
	txs, _ := s.ListTransactions(0, 10)
	if len(txs) != 2 || txs[0].Type != "transfer" || txs[0].TransferGroup == nil {
		t.Fatalf("legs = %+v", txs)
	}
	// Transfers don't count as budget spending.
	res, _ := s.DB.Exec(`INSERT INTO budgets (name, currency_code, limit_minor, period_start, period_end)
		VALUES ('B','USD',9999,'2026-03-01','2026-03-31')`)
	bid, _ := res.LastInsertId()
	s.DB.Exec(`UPDATE transactions SET budget_id = ?`, bid)
	if bs, _ := s.BudgetStatuses(); bs[0].SpentMinor != 0 {
		t.Fatalf("transfer counted as spending: %+v", bs[0])
	}
}

func TestCalendarProjectsScheduledAndShowsDone(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD"})
	b, _ := s.CreateAccount(Account{Name: "B", CurrencyCode: "USD"})
	s.CreateTransaction(Transaction{AccountID: a.ID, Kind: "income", AmountMinor: 500, OccurredOn: "2026-03-03"})
	s.CreateTransfer(Transfer{FromAccountID: a.ID, ToAccountID: b.ID, AmountMinor: 100, OccurredOn: "2026-03-04"})
	s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Rent", AmountMinor: 900, Frequency: "weekly", NextDueOn: "2026-02-27"})
	s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Tax", AmountMinor: 700, Frequency: "once", NextDueOn: "2026-03-20"})

	today := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	ev, err := s.Calendar("2026-03-01", "2026-03-31", today)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, e := range ev {
		count[e.Type+"/"+e.Status]++
	}
	// weekly Rent from 02-27: 03-06 (overdue), 03-13, 03-20, 03-27 (scheduled); one-off Tax 03-20.
	want := map[string]int{"income/done": 1, "transfer/done": 1, "payment/overdue": 1, "payment/scheduled": 4}
	for k, v := range want {
		if count[k] != v {
			t.Fatalf("count[%s] = %d, want %d (all: %v)", k, count[k], v, count)
		}
	}
	if _, err := s.Calendar("2026-01-01", "2026-12-31", today); err == nil {
		t.Fatal("huge range should fail")
	}
}

func TestKindColors(t *testing.T) {
	s := newTestStore(t)
	cs, _ := s.ListKindColors()
	if len(cs) != 4 {
		t.Fatalf("defaults = %v", cs)
	}
	if _, err := s.SetKindColor("payment", "#112233"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"red", "#12345", "#GGGGGG", "javascript:x"} {
		if _, err := s.SetKindColor("payment", bad); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
	if _, err := s.SetKindColor("nope", "#112233"); err != ErrNotFound {
		t.Fatalf("unknown kind = %v", err)
	}
}

func TestCategoriesAndBudgetsCRUD(t *testing.T) {
	s := newTestStore(t)
	cat, err := s.CreateCategory(Category{Name: " Food "})
	if err != nil || cat.Name != "Food" {
		t.Fatalf("category: %+v %v", cat, err)
	}
	if _, err := s.CreateCategory(Category{Name: "FOOD"}); err == nil {
		t.Fatal("duplicate category should fail")
	}
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD"})
	eur, _ := s.CreateAccount(Account{Name: "EUR", CurrencyCode: "EUR"})

	b, err := s.CreateBudget(Budget{Name: "Groceries", CategoryID: &cat.ID, CurrencyCode: "USD",
		LimitMinor: 5000, PeriodStart: "2026-03-01", PeriodEnd: "2026-03-31"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBudget(Budget{Name: "Bad", CurrencyCode: "USD", PeriodStart: "2026-03-31", PeriodEnd: "2026-03-01"}); err == nil {
		t.Fatal("inverted period should fail")
	}

	// Currency mismatch is rejected; matching currency counts toward the budget.
	if _, err := s.CreateTransaction(Transaction{AccountID: eur.ID, BudgetID: &b.ID, Kind: "expense", AmountMinor: 100, OccurredOn: "2026-03-02"}); err == nil {
		t.Fatal("currency mismatch should fail")
	}
	if _, err := s.CreateTransaction(Transaction{AccountID: usd.ID, BudgetID: &b.ID, CategoryID: &cat.ID, Kind: "expense", AmountMinor: 1200, OccurredOn: "2026-03-02"}); err != nil {
		t.Fatal(err)
	}
	bs, _ := s.BudgetStatuses()
	if len(bs) != 1 || bs[0].SpentMinor != 1200 || bs[0].RemainingMin != 3800 || bs[0].CategoryName == nil || *bs[0].CategoryName != "Food" {
		t.Fatalf("status: %+v", bs)
	}

	// Update: rename category, edit budget; currency locked while transactions are linked.
	other, _ := s.CreateCategory(Category{Name: "Fun"})
	if _, err := s.UpdateCategory(cat.ID, Category{Name: "fun"}); err == nil {
		t.Fatal("rename to existing name should fail")
	}
	if c, err := s.UpdateCategory(cat.ID, Category{Name: "FOOD"}); err != nil || c.Name != "FOOD" {
		t.Fatalf("rename to own name (case change): %+v %v", c, err)
	}
	if _, err := s.UpdateCategory(9999, Category{Name: "X"}); err != ErrNotFound {
		t.Fatalf("missing category = %v", err)
	}
	edit := Budget{Name: "Groceries 2", CategoryID: &other.ID, CurrencyCode: "USD", LimitMinor: 9000,
		PeriodStart: "2026-03-01", PeriodEnd: "2026-04-15"}
	if _, err := s.UpdateBudget(b.ID, edit); err != nil {
		t.Fatal(err)
	}
	edit.CurrencyCode = "EUR"
	if _, err := s.UpdateBudget(b.ID, edit); err == nil {
		t.Fatal("currency change with linked transactions should fail")
	}
	if _, err := s.UpdateBudget(9999, Budget{Name: "x", CurrencyCode: "USD", PeriodStart: "2026-03-01", PeriodEnd: "2026-03-02"}); err != ErrNotFound {
		t.Fatalf("missing budget = %v", err)
	}
	bs, _ = s.BudgetStatuses()
	if bs[0].Name != "Groceries 2" || bs[0].LimitMinor != 9000 || *bs[0].CategoryName != "Fun" || bs[0].RemainingMin != 7800 {
		t.Fatalf("after update: %+v", bs[0])
	}
	if _, err := s.UpdateBudget(b.ID, Budget{Name: "x", CurrencyCode: "USD", LimitMinor: 1, CategoryID: &cat.ID,
		PeriodStart: "2026-03-01", PeriodEnd: "2026-04-15"}); err != nil { // restore category link for the checks below
		t.Fatal(err)
	}

	if err := s.DeleteCategory(cat.ID); err == nil {
		t.Fatal("in-use category should not be deletable")
	}
	if err := s.DeleteBudget(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBudget(b.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v", err)
	}
	txs, _ := s.ListTransactions(usd.ID, 10)
	if len(txs) != 1 || txs[0].BudgetID != nil {
		t.Fatalf("transactions should be unlinked: %+v", txs)
	}
}
