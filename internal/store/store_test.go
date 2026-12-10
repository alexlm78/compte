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

func TestAutoRatesSettings(t *testing.T) {
	s := newTestStore(t)
	set, _ := s.GetSettings()
	if set.AutoRatesBanguat || set.AutoRatesECB {
		t.Fatalf("auto rates must be opt-in: %+v", set)
	}
	yes := true
	// partial update: flags only, the display currency is kept
	set, err := s.SetSettings(SettingsInput{AutoRatesECB: &yes})
	if err != nil || !set.AutoRatesECB || set.AutoRatesBanguat || set.DisplayCurrency != "USD" {
		t.Fatalf("flags only: %+v %v", set, err)
	}
	due, _ := s.AutoRatesDue("2026-12-09")
	if len(due) != 1 || due[0] != "ecb" {
		t.Fatalf("due: %v", due)
	}
	if err := s.MarkAutoRates("ecb", "2026-12-09"); err != nil {
		t.Fatal(err)
	}
	if due, _ = s.AutoRatesDue("2026-12-09"); len(due) != 0 {
		t.Fatalf("done today: %v", due)
	}
	if due, _ = s.AutoRatesDue("2026-12-10"); len(due) != 1 {
		t.Fatalf("next day: %v", due)
	}
}

func TestSpendingByCategory(t *testing.T) {
	s := newTestStore(t)
	food, _ := s.CreateCategory(Category{Name: "Food"})
	fun, _ := s.CreateCategory(Category{Name: "Fun"})
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD", OpeningMinor: 100000})
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ", OpeningMinor: 100000})
	mxn, _ := s.CreateAccount(Account{Name: "MXN", CurrencyCode: "MXN", OpeningMinor: 100000})
	mk := func(acc int64, kind string, minor int64, cat *int64, date string) {
		t.Helper()
		if _, err := s.CreateTransaction(Transaction{AccountID: acc, Kind: kind, AmountMinor: minor, CategoryID: cat, OccurredOn: date}); err != nil {
			t.Fatal(err)
		}
	}
	mk(usd.ID, "expense", 10000, &food.ID, "2026-05-02")
	mk(gtq.ID, "payment", 76529, &food.ID, "2026-05-03") // = 100.00 USD
	mk(usd.ID, "expense", 5000, &fun.ID, "2026-05-04")
	mk(usd.ID, "expense", 700, nil, "2026-05-05")        // no category
	mk(usd.ID, "income", 99999, &food.ID, "2026-05-06")  // income is not spending
	mk(usd.ID, "expense", 99999, &food.ID, "2026-06-01") // other month
	mk(mxn.ID, "expense", 4000, &fun.ID, "2026-05-07")   // no rate path
	if _, err := s.SaveRate(RateInput{From: "USD", To: "GTQ", Rate: "7.6529"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 1000, OccurredOn: "2026-05-08"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.SpendingByCategory("2026-05-01", "2026-05-31")
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != "USD" || got.TotalMinor != 20000+5000+700 || len(got.Categories) != 3 {
		t.Fatalf("totals: %+v", got)
	}
	if c := got.Categories[0]; c.Name != "Food" || c.Minor != 20000 || len(c.ByCurrency) != 2 {
		t.Fatalf("biggest first: %+v", c)
	}
	if c := got.Categories[2]; c.CategoryID != nil || c.Name != "" || c.Minor != 700 {
		t.Fatalf("uncategorized: %+v", c)
	}
	if len(got.Missing) != 1 || got.Missing[0] != "MXN" {
		t.Fatalf("missing: %v", got.Missing)
	}
	if _, err := s.SpendingByCategory("2026-05-31", "2026-05-01"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad range: %v", err)
	}
}

func TestExportCSVRows(t *testing.T) {
	s := newTestStore(t)
	usd, _ := s.CreateAccount(Account{Name: "=cmd|evil", CurrencyCode: "USD", OpeningMinor: 10000})
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ"})
	if _, err := s.SaveRate(RateInput{From: "USD", To: "GTQ", Rate: "7.6529"}); err != nil {
		t.Fatal(err)
	}
	mk := func(in Transaction) {
		t.Helper()
		if _, err := s.CreateTransaction(in); err != nil {
			t.Fatal(err)
		}
	}
	mk(Transaction{AccountID: usd.ID, Kind: "income", AmountMinor: 5000, OccurredOn: "2026-05-02", Description: "Pago, con coma"})
	mk(Transaction{AccountID: usd.ID, Kind: "expense", AmountMinor: 1250, OccurredOn: "2026-05-03", Description: "@sum"})
	mk(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: strPtr("USD"), ChargedMinor: i64(1000), OccurredOn: "2026-05-04"})
	mk(Transaction{AccountID: usd.ID, Kind: "expense", AmountMinor: 100, OccurredOn: "2026-06-01"})

	rows, err := s.ExportTransactions(0, "2026-05-01", "2026-05-31")
	if err != nil || len(rows) != 4 { // header + 3
		t.Fatalf("rows: %v %v", rows, err)
	}
	if rows[1][1] != "'=cmd|evil" || rows[1][4] != "50.00" || rows[2][4] != "-12.50" || rows[2][5] != "'@sum" {
		t.Fatalf("income/expense/escaping: %v %v", rows[1], rows[2])
	}
	if rows[3][2] != "GTQ" || rows[3][4] != "-76.53" || rows[3][8] != "USD" || rows[3][9] != "-10.00" {
		t.Fatalf("charged row: %v", rows[3])
	}
	if rows, _ = s.ExportTransactions(gtq.ID, "", ""); len(rows) != 2 {
		t.Fatalf("account filter: %v", rows)
	}
	if _, err := s.ExportTransactions(0, "nope", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad date: %v", err)
	}

	acc, err := s.ExportAccounts()
	if err != nil || len(acc) != 3 || acc[1][3] != "136.50" || acc[1][6] != "136.50" || acc[2][3] != "-76.53" || acc[2][6] != "-9.99" {
		t.Fatalf("accounts: %v %v", acc, err)
	}
}

func TestPeriodTotals(t *testing.T) {
	s := newTestStore(t)
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD", OpeningMinor: 100000})
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ", OpeningMinor: 100000})
	mxn, _ := s.CreateAccount(Account{Name: "MXN", CurrencyCode: "MXN", OpeningMinor: 100000})
	mk := func(acc int64, kind string, minor int64, date string) {
		t.Helper()
		if _, err := s.CreateTransaction(Transaction{AccountID: acc, Kind: kind, AmountMinor: minor, OccurredOn: date}); err != nil {
			t.Fatal(err)
		}
	}
	mk(usd.ID, "income", 50000, "2026-05-02")
	mk(usd.ID, "expense", 10000, "2026-05-10")
	mk(gtq.ID, "payment", 76529, "2026-05-11")
	mk(gtq.ID, "income", 153058, "2026-05-12")
	mk(usd.ID, "expense", 99999, "2026-06-01") // other month
	mk(mxn.ID, "expense", 4000, "2026-05-20")  // no rate path
	if _, err := s.SaveRate(RateInput{From: "USD", To: "GTQ", Rate: "7.6529"}); err != nil {
		t.Fatal(err)
	}
	// transfers are neither income nor expense
	if _, err := s.CreateTransfer(Transfer{FromAccountID: usd.ID, ToAccountID: gtq.ID, AmountMinor: 1000, OccurredOn: "2026-05-15"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.PeriodTotals("2026-05-01", "2026-05-31")
	if err != nil {
		t.Fatal(err)
	}
	// income 500.00 USD + 153058 GTQ (=200.00 USD); expense 100.00 USD + 76529 GTQ (=100.00 USD)
	if got.Currency != "USD" || got.IncomeMinor != 70000 || got.ExpenseMinor != 20000 || got.NetMinor != 50000 {
		t.Fatalf("totals: %+v", got)
	}
	if len(got.Missing) != 1 || got.Missing[0] != "MXN" || len(got.ByCurrency) != 3 {
		t.Fatalf("missing/by currency: %+v", got)
	}
	if _, err := s.PeriodTotals("2026-05-31", "2026-05-01"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad range: %v", err)
	}
}

func TestSettingsAndSummary(t *testing.T) {
	s := newTestStore(t)
	if set, err := s.GetSettings(); err != nil || set.DisplayCurrency != "USD" {
		t.Fatalf("default setting: %+v %v", set, err)
	}
	if _, err := s.SetSettings(SettingsInput{DisplayCurrency: "ZZZ"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown currency: %v", err)
	}

	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD", OpeningMinor: 10000})
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ", OpeningMinor: 76529})
	eur, _ := s.CreateAccount(Account{Name: "EUR", CurrencyCode: "EUR", OpeningMinor: 9200})
	mxn, _ := s.CreateAccount(Account{Name: "MXN", CurrencyCode: "MXN", OpeningMinor: 5000})
	_ = usd
	_ = gtq
	_ = eur
	_ = mxn

	// no rates: only USD counts; the rest are reported missing
	sum, err := s.Summary()
	if err != nil || sum.Currency != "USD" || sum.TotalMinor != 10000 {
		t.Fatalf("no rates: %+v %v", sum, err)
	}
	if len(sum.Missing) != 3 || sum.Missing[0] != "EUR" {
		t.Fatalf("missing: %v", sum.Missing)
	}

	// USD→GTQ (Banguat style) and USD→EUR; inverse and 2-hop paths
	if _, err := s.SaveRate(RateInput{From: "USD", To: "GTQ", Rate: "7.6529", Source: "banguat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRate(RateInput{From: "USD", To: "EUR", Rate: "0.92"}); err != nil {
		t.Fatal(err)
	}
	sum, _ = s.Summary()
	if sum.TotalMinor != 10000+10000+10000 { // USD + 765.29 GTQ + 92.00 EUR
		t.Fatalf("usd view total: %+v", sum)
	}
	if len(sum.Missing) != 1 || sum.Missing[0] != "MXN" {
		t.Fatalf("missing after rates: %v", sum.Missing)
	}

	// display in GTQ: USD direct inverse of stored, EUR via USD (two hops)
	if set, err := s.SetSettings(SettingsInput{DisplayCurrency: " gtq "}); err != nil || set.DisplayCurrency != "GTQ" {
		t.Fatalf("set: %+v %v", set, err)
	}
	sum, _ = s.Summary()
	var eurRow SummaryAccount
	for _, a := range sum.Accounts {
		if a.CurrencyCode == "EUR" {
			eurRow = a
		}
	}
	if eurRow.Via != "USD" || eurRow.ConvertedMinor == nil || *eurRow.ConvertedMinor != 76529 {
		t.Fatalf("eur via usd: %+v", eurRow)
	}
	if sum.TotalMinor != 76529*3 {
		t.Fatalf("gtq view total: %d", sum.TotalMinor)
	}

	// the display currency can't be deleted until another is chosen
	if err := s.DeleteCurrency("GTQ"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete display currency: %v", err)
	}
}

func TestDisplayConversionOfBudgetsPaymentsAndCalendar(t *testing.T) {
	s := newTestStore(t) // display currency USD
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ", OpeningMinor: 1000000})
	usd, _ := s.CreateAccount(Account{Name: "USD", CurrencyCode: "USD"})
	if _, err := s.SaveRate(RateInput{From: "USD", To: "GTQ", Rate: "7.6529", Source: "banguat"}); err != nil {
		t.Fatal(err)
	}

	b, err := s.CreateBudget(Budget{Name: "Food", CurrencyCode: "GTQ", LimitMinor: 765290, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31"})
	if err != nil {
		t.Fatal(err)
	}
	usdBudget, _ := s.CreateBudget(Budget{Name: "Same", CurrencyCode: "USD", LimitMinor: 100, PeriodStart: "2026-12-01", PeriodEnd: "2026-12-31"})
	if _, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", AmountMinor: 153058, BudgetID: &b.ID, OccurredOn: "2026-12-05"}); err != nil {
		t.Fatal(err)
	}
	statuses, _ := s.BudgetStatuses()
	for _, st := range statuses {
		switch st.ID {
		case b.ID:
			d := st.Display
			if d == nil || d.Currency != "USD" || d.LimitMinor != 100000 || d.SpentMinor != 20000 || d.RemainingMinor != 80000 {
				t.Fatalf("budget display: %+v", d)
			}
		case usdBudget.ID:
			if st.Display != nil {
				t.Fatalf("budget already in display currency must have no display: %+v", st.Display)
			}
		}
	}

	p, err := s.CreateScheduledPayment(ScheduledPayment{Name: "Internet", AccountID: gtq.ID, AmountMinor: 76529, NextDueOn: "2026-12-20"})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListScheduledPayments()
	if len(list) != 1 || list[0].CurrencyCode != "GTQ" || list[0].AccountCurrency != "GTQ" ||
		list[0].Display == nil || list[0].Display.Minor != 10000 {
		t.Fatalf("scheduled display: %+v", list)
	}
	ev, err := s.Calendar("2026-12-01", "2026-12-31", time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	foundSched, foundDone := false, false
	for _, e := range ev {
		if e.PaymentID != nil && *e.PaymentID == p.ID && e.Display != nil && e.Display.Minor == 10000 {
			foundSched = true
		}
		if e.TxID != nil && e.Display != nil && e.Display.Minor == 20000 {
			foundDone = true
		}
	}
	if !foundSched || !foundDone {
		t.Fatalf("calendar display: sched=%v done=%v %+v", foundSched, foundDone, ev)
	}
	_ = usd

	// no rate path: no display, no error
	if _, err := s.CreateAccount(Account{Name: "MXN", CurrencyCode: "MXN"}); err != nil {
		t.Fatal(err)
	}
	mxn, _ := s.ListAccounts()
	var mxnID int64
	for _, a := range mxn {
		if a.CurrencyCode == "MXN" {
			mxnID = a.ID
		}
	}
	if _, err := s.CreateScheduledPayment(ScheduledPayment{Name: "Peso", AccountID: mxnID, AmountMinor: 500, NextDueOn: "2026-12-21"}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListScheduledPayments()
	for _, l := range list {
		if l.Name == "Peso" && l.Display != nil {
			t.Fatalf("no rate path must give no display: %+v", l.Display)
		}
	}
}

func TestChargeCurrencyOnTransactionsAndScheduled(t *testing.T) {
	s := newTestStore(t)
	gtq, _ := s.CreateAccount(Account{Name: "GTQ", CurrencyCode: "GTQ", OpeningMinor: 1000000})
	usd := "USD"

	// no rate yet: refuse
	if _, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &usd, ChargedMinor: i64(1000)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no rate: %v", err)
	}
	if _, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &usd}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing charged_minor: %v", err)
	}
	if n, _ := s.ListRates(); len(n) != 0 {
		t.Fatalf("failed creates must not save rates: %v", n)
	}

	// typed rate: charged 10.00 USD at 7.6529 -> 76.53 GTQ (rounded half up); rate remembered
	tx, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &usd, ChargedMinor: i64(1000),
		Rate: "7.6529", RateSource: "banguat", OccurredOn: "2026-12-09"})
	if err != nil || tx.AmountMinor != 7653 || tx.ChargedMinor == nil || *tx.ChargedMinor != 1000 || tx.Rate != "7.6529" {
		t.Fatalf("charged tx: %+v %v", tx, err)
	}
	if got := balanceOf(t, s, gtq.ID); got != 1000000-7653 {
		t.Fatalf("balance %d", got)
	}
	if r, _ := s.ListRates(); len(r) != 1 || r[0].Source != "banguat" {
		t.Fatalf("rate saved: %+v", r)
	}
	listed, _ := s.ListTransactions(gtq.ID, 10)
	if listed[0].ChargedCurrency == nil || *listed[0].ChargedCurrency != "USD" || *listed[0].ChargedMinor != 1000 {
		t.Fatalf("listed charge: %+v", listed[0])
	}

	// stored rate used when none given; billed in the account's own currency = plain movement
	tx2, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &usd, ChargedMinor: i64(100)})
	if err != nil || tx2.AmountMinor != 765 {
		t.Fatalf("stored rate: %+v %v", tx2, err)
	}
	g := "GTQ"
	tx3, err := s.CreateTransaction(Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &g, ChargedMinor: i64(500)})
	if err != nil || tx3.AmountMinor != 500 || tx3.ChargedCurrency != nil {
		t.Fatalf("same currency: %+v %v", tx3, err)
	}

	// editing: unchanged amount keeps the billed info; a changed amount drops it
	kept, err := s.UpdateTransaction(tx.ID, Transaction{AccountID: gtq.ID, Kind: "expense", AmountMinor: tx.AmountMinor, Description: "x", OccurredOn: "2026-12-09"})
	if err != nil || kept.ChargedCurrency == nil || *kept.ChargedMinor != 1000 {
		t.Fatalf("keep: %+v %v", kept, err)
	}
	re, err := s.UpdateTransaction(tx.ID, Transaction{AccountID: gtq.ID, Kind: "expense", ChargedCurrency: &usd, ChargedMinor: i64(2000), Rate: "7.7"})
	if err != nil || re.AmountMinor != 15400 || *re.ChargedMinor != 2000 {
		t.Fatalf("recompute: %+v %v", re, err)
	}
	dropped, err := s.UpdateTransaction(tx.ID, Transaction{AccountID: gtq.ID, Kind: "expense", AmountMinor: 9999, OccurredOn: "2026-12-09"})
	if err != nil || dropped.ChargedCurrency != nil {
		t.Fatalf("drop: %+v %v", dropped, err)
	}

	// scheduled payment billed in USD from the GTQ account
	p, err := s.CreateScheduledPayment(ScheduledPayment{Name: "SaaS", AccountID: gtq.ID, AmountMinor: 2000, CurrencyCode: " usd ", NextDueOn: "2026-12-20", Frequency: "monthly"})
	if err != nil || p.CurrencyCode != "USD" || p.AccountCurrency != "GTQ" {
		t.Fatalf("scheduled: %+v %v", p, err)
	}
	if _, err := s.CreateScheduledPayment(ScheduledPayment{Name: "Bad", AccountID: gtq.ID, AmountMinor: 1, CurrencyCode: "ZZZ", NextDueOn: "2026-12-20"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown billing currency: %v", err)
	}
	same, _ := s.CreateScheduledPayment(ScheduledPayment{Name: "Plain", AccountID: gtq.ID, AmountMinor: 100, CurrencyCode: "GTQ", NextDueOn: "2026-12-21"})
	if same.CurrencyCode != "GTQ" {
		t.Fatalf("same-currency scheduled: %+v", same)
	}
	before := balanceOf(t, s, gtq.ID)
	applied, err := s.ApplyPaymentWithRate(p.ID, "2026-12-20", "7.8", "manual")
	if err != nil || applied.AmountMinor != 15600 || *applied.ChargedMinor != 2000 || applied.Rate != "7.80" {
		t.Fatalf("apply: %+v %v", applied, err)
	}
	if got := balanceOf(t, s, gtq.ID); got != before-15600 {
		t.Fatalf("balance after apply: %d want %d", got, before-15600)
	}
	// next occurrence uses the (now newest) stored rate when none is typed
	again, err := s.ApplyPaymentWithRate(p.ID, "2027-01-20", "", "")
	if err != nil || again.AmountMinor != 15600 {
		t.Fatalf("second apply: %+v %v", again, err)
	}

	// the currency can't be deleted or re-scaled while payments/movements are billed in it
	if err := s.DeleteCurrency("USD"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete billed currency: %v", err)
	}
	two, zero := 2, 0
	_ = two
	if _, err := s.UpdateCurrency("USD", CurrencyInput{Name: "US Dollar", MinorUnit: &zero}); !errors.Is(err, ErrConflict) {
		t.Fatalf("rescale billed currency: %v", err)
	}
}

func i64(v int64) *int64      { return &v }
func strPtr(v string) *string { return &v }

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
