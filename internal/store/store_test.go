package store

import (
	"errors"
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

func TestAccountUpdateArchiveDelete(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD", OpeningMinor: 1000})
	// Unused account: currency can change and it can be deleted.
	if u, err := s.UpdateAccount(a.ID, Account{Name: " Main ", Kind: "savings", CurrencyCode: "EUR", OpeningMinor: 2000}); err != nil ||
		u.Name != "Main" || u.CurrencyCode != "EUR" || u.BalanceMinor != 2000 {
		t.Fatalf("update: %+v %v", u, err)
	}
	if _, err := s.UpdateAccount(9999, Account{Name: "x", CurrencyCode: "USD"}); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}
	b, _ := s.CreateAccount(Account{Name: "B", CurrencyCode: "USD"})
	if err := s.DeleteAccount(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccount(b.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v", err)
	}

	// With history: currency locked, delete conflicts, archive works (after removing schedules).
	s.CreateTransaction(Transaction{AccountID: a.ID, Kind: "expense", AmountMinor: 500})
	p, _ := s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Rent", AmountMinor: 100, Frequency: "monthly", NextDueOn: "2026-03-01"})
	if _, err := s.UpdateAccount(a.ID, Account{Name: "Main", CurrencyCode: "USD"}); err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("currency lock should be ErrInvalid, got %v", err)
	}
	if err := s.DeleteAccount(a.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete in use = %v", err)
	}
	if _, err := s.UpdateAccount(a.ID, Account{Name: "Main", CurrencyCode: "EUR", Archived: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("archive with active schedule = %v", err)
	}
	s.DeleteScheduledPayment(p.ID)
	u, err := s.UpdateAccount(a.ID, Account{Name: "Main", CurrencyCode: "EUR", OpeningMinor: 2000, Archived: true})
	if err != nil || !u.Archived {
		t.Fatalf("archive: %+v %v", u, err)
	}
	if act, _ := s.ListAccounts(); len(act) != 0 {
		t.Fatalf("archived account still active: %+v", act)
	}
	if all, _ := s.ListAllAccounts(); len(all) != 1 || all[0].BalanceMinor != 1500 {
		t.Fatalf("all accounts: %+v", all)
	}
	if u, _ := s.UpdateAccount(a.ID, Account{Name: "Main", CurrencyCode: "EUR", OpeningMinor: 2000}); u.Archived {
		t.Fatal("restore failed")
	}
}

func TestTransactionUpdateDelete(t *testing.T) {
	s := newTestStore(t)
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD", OpeningMinor: 10000})
	eur, _ := s.CreateAccount(Account{Name: "EUR", CurrencyCode: "EUR"})
	res, _ := s.DB.Exec(`INSERT INTO budgets (name, currency_code, limit_minor, period_start, period_end)
		VALUES ('B','USD',9999,'2026-03-01','2026-03-31')`)
	bid, _ := res.LastInsertId()

	tx, _ := s.CreateTransaction(Transaction{AccountID: usd.ID, Kind: "expense", AmountMinor: 1000, OccurredOn: "2026-03-02"})
	u, err := s.UpdateTransaction(tx.ID, Transaction{AccountID: usd.ID, BudgetID: &bid, Kind: "income", AmountMinor: 2500,
		Description: "Refund", OccurredOn: "2026-03-09"})
	if err != nil || u.Kind != "income" || u.AmountMinor != 2500 || u.OccurredOn != "2026-03-09" || u.BudgetID == nil {
		t.Fatalf("update: %+v %v", u, err)
	}
	for name, bad := range map[string]Transaction{
		"zero amount":  {AccountID: usd.ID, Kind: "expense", AmountMinor: 0},
		"bad kind":     {AccountID: usd.ID, Kind: "transfer", AmountMinor: 1},
		"bad date":     {AccountID: usd.ID, Kind: "expense", AmountMinor: 1, OccurredOn: "03/02/2026"},
		"budget curr":  {AccountID: eur.ID, BudgetID: &bid, Kind: "expense", AmountMinor: 1},
		"unknown acct": {AccountID: 9999, Kind: "expense", AmountMinor: 1},
	} {
		if _, err := s.UpdateTransaction(tx.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := s.UpdateTransaction(9999, Transaction{AccountID: usd.ID, Kind: "expense", AmountMinor: 1}); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}
	if err := s.DeleteTransaction(tx.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTransaction(tx.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v", err)
	}
}

func TestTransferEditDeleteAsPair(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD", OpeningMinor: 10000})
	b, _ := s.CreateAccount(Account{Name: "B", CurrencyCode: "USD"})
	s.CreateTransfer(Transfer{FromAccountID: a.ID, ToAccountID: b.ID, AmountMinor: 4000, OccurredOn: "2026-03-05"})
	legs, _ := s.ListTransactions(0, 10)
	leg := legs[0]

	if _, err := s.UpdateTransaction(leg.ID, Transaction{AccountID: b.ID + 1, Kind: leg.Kind, AmountMinor: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("changing transfer account = %v", err)
	}
	if _, err := s.UpdateTransaction(leg.ID, Transaction{AmountMinor: 1500, Description: "Rent share", OccurredOn: "2026-03-06"}); err != nil {
		t.Fatal(err)
	}
	accs, _ := s.ListAccounts()
	if accs[0].BalanceMinor != 8500 || accs[1].BalanceMinor != 1500 {
		t.Fatalf("both legs should update: %+v", accs)
	}
	if err := s.DeleteTransaction(leg.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.ListTransactions(0, 10); len(left) != 0 {
		t.Fatalf("both legs should be deleted: %+v", left)
	}
}

func TestDeleteAppliedPaymentRewindsSchedule(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD"})
	m, _ := s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Rent", AmountMinor: 900, Frequency: "monthly", NextDueOn: "2026-03-01"})
	one, _ := s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Tax", AmountMinor: 700, Frequency: "once", NextDueOn: "2026-03-10"})

	t1, _ := s.ApplyPayment(m.ID, "2026-03-01")
	t2, _ := s.ApplyPayment(m.ID, "2026-04-01") // schedule now at 2026-05-01
	t3, _ := s.ApplyPayment(one.ID, "2026-03-10")
	nextOf := func(id int64) string {
		for _, p := range mustList(t, s) {
			if p.ID == id {
				return p.NextDueOn
			}
		}
		return "(inactive)"
	}
	if nextOf(one.ID) != "(inactive)" {
		t.Fatal("once payment should be inactive after applying")
	}

	// Deleting the latest application rewinds; an older one doesn't.
	if err := s.DeleteTransaction(t1.ID); err != nil {
		t.Fatal(err)
	}
	if got := nextOf(m.ID); got != "2026-05-01" {
		t.Fatalf("older delete moved schedule: %s", got)
	}
	if err := s.DeleteTransaction(t2.ID); err != nil {
		t.Fatal(err)
	}
	if got := nextOf(m.ID); got != "2026-04-01" {
		t.Fatalf("latest delete should rewind to 2026-04-01, got %s", got)
	}
	if err := s.DeleteTransaction(t3.ID); err != nil {
		t.Fatal(err)
	}
	if got := nextOf(one.ID); got != "2026-03-10" {
		t.Fatalf("one-off should reactivate, got %s", got)
	}
}

func mustList(t *testing.T, s *Store) []ScheduledPayment {
	t.Helper()
	l, err := s.ListScheduledPayments()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestScheduledUpdateDelete(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.CreateAccount(Account{Name: "A", CurrencyCode: "USD"})
	p, _ := s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Rent", AmountMinor: 900, Frequency: "monthly", NextDueOn: "2026-03-10"})

	u, err := s.UpdateScheduledPayment(p.ID, ScheduledPayment{AccountID: a.ID, Name: " Rent 2 ", AmountMinor: 950,
		Frequency: "weekly", NextDueOn: "2026-03-12", RemindDaysBefore: 5})
	if err != nil || u.Name != "Rent 2" || u.Frequency != "weekly" {
		t.Fatalf("update: %+v %v", u, err)
	}
	for name, bad := range map[string]ScheduledPayment{
		"no name":  {AccountID: a.ID, AmountMinor: 1, Frequency: "monthly", NextDueOn: "2026-03-12"},
		"freq":     {AccountID: a.ID, Name: "x", AmountMinor: 1, Frequency: "daily", NextDueOn: "2026-03-12"},
		"date":     {AccountID: a.ID, Name: "x", AmountMinor: 1, Frequency: "monthly", NextDueOn: "tomorrow"},
		"remind":   {AccountID: a.ID, Name: "x", AmountMinor: 1, Frequency: "monthly", NextDueOn: "2026-03-12", RemindDaysBefore: 99},
		"bad acct": {AccountID: 9999, Name: "x", AmountMinor: 1, Frequency: "monthly", NextDueOn: "2026-03-12"},
	} {
		if _, err := s.UpdateScheduledPayment(p.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if _, err := s.UpdateScheduledPayment(9999, u); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}

	// A reminder generated for the old due date must not show after changing it.
	s.GenerateReminders(time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC))
	if r, _ := s.PendingReminders(); len(r) != 1 {
		t.Fatalf("reminders = %d", len(r))
	}
	s.UpdateScheduledPayment(p.ID, ScheduledPayment{AccountID: a.ID, Name: "Rent 2", AmountMinor: 950, Frequency: "weekly", NextDueOn: "2026-06-01"})
	if r, _ := s.PendingReminders(); len(r) != 0 {
		t.Fatalf("stale reminder shown: %+v", r)
	}

	// No history: hard delete. With history: deactivated, history kept.
	if err := s.DeleteScheduledPayment(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteScheduledPayment(p.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v", err)
	}
	q, _ := s.CreateScheduledPayment(ScheduledPayment{AccountID: a.ID, Name: "Net", AmountMinor: 100, Frequency: "monthly", NextDueOn: "2026-03-01"})
	s.ApplyPayment(q.ID, "2026-03-01")
	if err := s.DeleteScheduledPayment(q.ID); err != nil {
		t.Fatal(err)
	}
	var apps int
	s.DB.QueryRow(`SELECT COUNT(*) FROM payment_applications WHERE scheduled_payment_id = ?`, q.ID).Scan(&apps)
	if apps != 1 || len(mustList(t, s)) != 0 {
		t.Fatalf("history kept? apps=%d active=%d", apps, len(mustList(t, s)))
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

func TestCurrencyCRUD(t *testing.T) {
	s := newTestStore(t)
	two, zero := 2, 0

	c, err := s.CreateCurrency(CurrencyInput{Code: " jpy ", Name: " Yen ", MinorUnit: &zero})
	if err != nil || c.Code != "JPY" || c.Name != "Yen" || c.MinorUnit != 0 {
		t.Fatalf("create: %+v %v", c, err)
	}
	if _, err := s.CreateCurrency(CurrencyInput{Code: "JPY", Name: "Yen", MinorUnit: &zero}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, bad := range []CurrencyInput{
		{Code: "JP", Name: "x", MinorUnit: &two},
		{Code: "J1Y", Name: "x", MinorUnit: &two},
		{Code: "ABC", Name: "", MinorUnit: &two},
		{Code: "ABC", Name: "x"},
	} {
		if _, err := s.CreateCurrency(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v should be invalid, got %v", bad, err)
		}
	}
	if _, err := s.CreateCurrency(CurrencyInput{Code: "ABC", Name: "x", MinorUnit: func() *int { n := 5; return &n }()}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("minor_unit 5: %v", err)
	}

	// unused: decimals and name editable, delete ok
	c, err = s.UpdateCurrency("JPY", CurrencyInput{Name: "Japanese Yen", MinorUnit: &two})
	if err != nil || c.Name != "Japanese Yen" || c.MinorUnit != 2 {
		t.Fatalf("update unused: %+v %v", c, err)
	}

	// used by an account and a scheduled payment: counts, name ok, decimals locked, delete 409
	acc, _ := s.CreateAccount(Account{Name: "Yen", CurrencyCode: "JPY"})
	if _, err := s.CreateScheduledPayment(ScheduledPayment{Name: "Rent", AccountID: acc.ID, AmountMinor: 1000, NextDueOn: "2030-01-01"}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListCurrencies()
	for _, l := range list {
		if l.Code == "JPY" && (l.Accounts != 1 || l.Scheduled != 1) {
			t.Fatalf("usage counts: %+v", l)
		}
	}
	if _, err := s.UpdateCurrency("JPY", CurrencyInput{Name: "Yen", MinorUnit: &zero}); !errors.Is(err, ErrConflict) {
		t.Fatalf("decimals change while used: %v", err)
	}
	if _, err := s.UpdateCurrency("JPY", CurrencyInput{Name: "Yen!", MinorUnit: &two}); err != nil {
		t.Fatalf("rename while used: %v", err)
	}
	if err := s.DeleteCurrency("JPY"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete used: %v", err)
	}

	// free it: remove schedule and account, then delete
	ps, _ := s.ListScheduledPayments()
	if err := s.DeleteScheduledPayment(ps[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccount(acc.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCurrency("JPY"); err != nil {
		t.Fatalf("delete free: %v", err)
	}
	if err := s.DeleteCurrency("JPY"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if _, err := s.UpdateCurrency("JPY", CurrencyInput{Name: "x", MinorUnit: &two}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func balanceOf(t *testing.T, s *Store, id int64) int64 {
	t.Helper()
	list, err := s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.ID == id {
			return a.BalanceMinor
		}
	}
	t.Fatalf("account %d not found", id)
	return 0
}

func TestCrossCurrencyTransfer(t *testing.T) {
	s := newTestStore(t)
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD", OpeningMinor: 100000})
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ"})
	day := "2026-12-09"

	// no stored rate and none given
	if _, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 10000}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing rate: %v", err)
	}
	if _, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 10000, Rate: "abc"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad rate: %v", err)
	}
	if _, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 10000, Rate: "7.5", RateSource: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad source: %v", err)
	}
	if n, _ := s.ListRates(); len(n) != 0 {
		t.Fatalf("failed transfers must not save rates: %v", n)
	}

	// manual rate: amounts differ per leg and the rate is remembered
	tr, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 10000,
		Rate: "7.6529", RateSource: "banguat", OccurredOn: day})
	if err != nil || tr.ToAmountMinor != 76529 || tr.Rate != "7.6529" {
		t.Fatalf("transfer: %+v %v", tr, err)
	}
	if got := balanceOf(t, s, usd.ID); got != 90000 {
		t.Fatalf("usd balance %d", got)
	}
	if got := balanceOf(t, s, gtq.ID); got != 76529 {
		t.Fatalf("gtq balance %d", got)
	}
	rates, _ := s.ListRates()
	if len(rates) != 1 || rates[0].Source != "banguat" || rates[0].Rate != "7.6529" {
		t.Fatalf("saved rate: %+v", rates)
	}

	// stored rate used when none given; reverse direction uses the inverse
	back, err := s.CreateTransfer(Transfer{FromAccountID: gtq.ID, ToAccountID: usd.ID, AmountMinor: 76529, OccurredOn: day})
	if err != nil || back.ToAmountMinor != 10000 || back.RateSource != "banguat" {
		t.Fatalf("reverse transfer: %+v %v", back, err)
	}
	same, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 100, OccurredOn: day})
	if err != nil || same.ToAmountMinor != 765 {
		t.Fatalf("stored rate transfer: %+v %v", same, err)
	}

	// editing one leg of a cross-currency transfer changes only that leg's amount
	txs, _ := s.ListTransactions(gtq.ID, 10)
	var incomeLeg Transaction
	for _, x := range txs {
		if x.TransferGroup != nil && *x.TransferGroup == tr.Group {
			incomeLeg = x
		}
	}
	if incomeLeg.ID == 0 {
		t.Fatal("income leg not found")
	}
	if _, err := s.UpdateTransaction(incomeLeg.ID, Transaction{AmountMinor: 76000, Description: "ajustado", OccurredOn: day}); err != nil {
		t.Fatal(err)
	}
	usdTxs, _ := s.ListTransactions(usd.ID, 10)
	for _, x := range usdTxs {
		if x.TransferGroup != nil && *x.TransferGroup == tr.Group {
			if x.AmountMinor != 10000 || x.Description != "ajustado" {
				t.Fatalf("other leg: amount %d desc %q", x.AmountMinor, x.Description)
			}
		}
	}

	// deleting a currency removes its stored rates
	if err := s.DeleteTransaction(incomeLeg.ID); err != nil {
		t.Fatal(err)
	}
	for _, a := range []int64{usd.ID, gtq.ID} {
		txs, _ := s.ListTransactions(a, 50)
		for _, x := range txs {
			if err := s.DeleteTransaction(x.ID); err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
		}
	}
	if err := s.DeleteAccount(gtq.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCurrency("GTQ"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.ListRates(); len(n) != 0 {
		t.Fatalf("rates should go with the currency: %+v", n)
	}
}

func TestResetPassword(t *testing.T) {
	s := newTestStore(t)
	u, err := s.UserByEmail("alejandro@kreaker.dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(u.ID, "h1", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(u.Email, "newhash"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.UserByEmail(u.Email)
	if got.PasswordHash != "newhash" {
		t.Fatalf("hash not updated: %q", got.PasswordHash)
	}
	if _, err := s.UserBySession("h1", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session should be revoked, got %v", err)
	}
	if err := s.ResetPassword("nobody@x.dev", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}
