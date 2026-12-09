import { test } from "node:test";
import assert from "node:assert/strict";
import { openDb } from "./db.js";
import { ConflictError, InvalidError, NotFoundError, Store, nextDue } from "./store.js";
import { formatMoney, parseMoney } from "./money.js";

const migrations = new URL("../../migrations", import.meta.url).pathname;
const newStore = () => new Store(openDb(":memory:", migrations));

test("money round trip", () => {
  assert.equal(parseMoney("12.34"), 1234);
  assert.equal(parseMoney("-1.5"), -150);
  assert.equal(formatMoney(-150), "-1.50");
  assert.throws(() => parseMoney("1.234"));
  assert.throws(() => parseMoney("abc"));
});

test("currency CRUD with usage counts and locks", () => {
  const s = newStore();
  const c = s.createCurrency({ code: " jpy ", name: " Yen ", minor_unit: 0 });
  assert.deepEqual([c.code, c.name, c.minor_unit], ["JPY", "Yen", 0]);
  assert.throws(() => s.createCurrency({ code: "JPY", name: "Yen", minor_unit: 0 }), ConflictError);
  for (const bad of [
    { code: "JP", name: "x", minor_unit: 2 },
    { code: "J1Y", name: "x", minor_unit: 2 },
    { code: "ABC", name: "", minor_unit: 2 },
    { code: "ABC", name: "x" },
    { code: "ABC", name: "x", minor_unit: 5 },
  ]) {
    assert.throws(() => s.createCurrency(bad), InvalidError);
  }
  assert.equal(s.updateCurrency("JPY", { name: "Japanese Yen", minor_unit: 2 }).minor_unit, 2);

  const acc = s.createAccount({ name: "Yen", currency_code: "JPY" });
  s.createScheduledPayment({ name: "Rent", account_id: acc.id, amount_minor: 1000, next_due_on: "2030-01-01" });
  const used = s.listCurrencies().find((x) => x.code === "JPY");
  assert.equal(used?.accounts, 1);
  assert.equal(used?.scheduled, 1);
  assert.throws(() => s.updateCurrency("JPY", { name: "Yen", minor_unit: 0 }), ConflictError);
  assert.equal(s.updateCurrency("JPY", { name: "Yen!", minor_unit: 2 }).name, "Yen!");
  assert.throws(() => s.deleteCurrency("JPY"), ConflictError);

  s.deleteScheduledPayment(s.listScheduledPayments()[0]!.id);
  s.deleteAccount(acc.id);
  s.deleteCurrency("JPY");
  assert.throws(() => s.deleteCurrency("JPY"), NotFoundError);
  assert.throws(() => s.updateCurrency("JPY", { name: "x", minor_unit: 2 }), NotFoundError);
});

test("account balance", () => {
  const s = newStore();
  const a = s.createAccount({ name: "Main", currency_code: "USD", opening_minor: 10000 });
  s.createTransaction({ account_id: a.id, kind: "expense", amount_minor: 2500 });
  s.createTransaction({ account_id: a.id, kind: "income", amount_minor: 500 });
  assert.equal(s.listAccounts()[0]?.balance_minor, 8000);
});

test("apply payment advances schedule with month clamping", () => {
  const s = newStore();
  const a = s.createAccount({ name: "Main", currency_code: "USD" });
  const p = s.createScheduledPayment({
    account_id: a.id, name: "Rent", amount_minor: 90000, frequency: "monthly", next_due_on: "2026-01-31",
  });
  s.applyPayment(p.id, "2026-01-30");
  assert.equal(s.listScheduledPayments()[0]?.next_due_on, "2026-02-28");
  assert.deepEqual(nextDue("2026-03-10", "once"), ["2026-03-10", false]);
});

test("categories and budgets CRUD with currency check", () => {
  const s = newStore();
  const cat = s.createCategory({ name: " Food " });
  assert.equal(cat.name, "Food");
  assert.throws(() => s.createCategory({ name: "FOOD" }));
  const usd = s.createAccount({ name: "USD", currency_code: "USD" });
  const eur = s.createAccount({ name: "EUR", currency_code: "EUR" });
  const b = s.createBudget({
    name: "Groceries", category_id: cat.id, currency_code: "USD", limit_minor: 5000,
    period_start: "2026-03-01", period_end: "2026-03-31",
  });
  assert.throws(() => s.createBudget({ name: "Bad", currency_code: "USD", period_start: "2026-03-31", period_end: "2026-03-01" }));
  assert.throws(() => s.createTransaction({ account_id: eur.id, budget_id: b.id, kind: "expense", amount_minor: 100 }));
  s.createTransaction({ account_id: usd.id, budget_id: b.id, kind: "expense", amount_minor: 1200, occurred_on: "2026-03-02" });
  const st = s.budgetStatuses()[0]!;
  assert.equal(st.spent_minor, 1200);
  assert.equal(st.remaining_minor, 3800);
  assert.equal(st.category_name, "Food");
  // update
  const other = s.createCategory({ name: "Fun" });
  assert.throws(() => s.updateCategory(cat.id, { name: "fun" }));
  assert.equal(s.updateCategory(cat.id, { name: "FOOD" }).name, "FOOD");
  assert.throws(() => s.updateCategory(9999, { name: "X" }));
  const edit = {
    name: "Groceries 2", category_id: other.id, currency_code: "USD", limit_minor: 9000,
    period_start: "2026-03-01", period_end: "2026-04-15",
  };
  s.updateBudget(b.id, edit);
  assert.throws(() => s.updateBudget(b.id, { ...edit, currency_code: "EUR" })); // linked tx
  assert.throws(() => s.updateBudget(9999, edit));
  const after = s.budgetStatuses()[0]!;
  assert.equal(after.name, "Groceries 2");
  assert.equal(after.category_name, "Fun");
  assert.equal(after.remaining_minor, 7800);
  s.updateBudget(b.id, { ...edit, category_id: cat.id });
  assert.throws(() => s.deleteCategory(cat.id)); // in use by the budget
  s.deleteBudget(b.id);
  assert.throws(() => s.deleteBudget(b.id));
  assert.equal(s.listTransactions(usd.id)[0]?.budget_id, null);
});

test("transfers keep balances and are excluded from budgets", () => {
  const s = newStore();
  const a = s.createAccount({ name: "A", currency_code: "USD", opening_minor: 10000 });
  const b = s.createAccount({ name: "B", currency_code: "USD" });
  const e = s.createAccount({ name: "E", currency_code: "EUR" });
  assert.throws(() => s.createTransfer({ from_account_id: a.id, to_account_id: a.id, amount_minor: 1 }));
  assert.throws(() => s.createTransfer({ from_account_id: a.id, to_account_id: e.id, amount_minor: 1 }));
  s.createTransfer({ from_account_id: a.id, to_account_id: b.id, amount_minor: 4000, occurred_on: "2026-03-05" });
  const bal = Object.fromEntries(s.listAccounts().map((x) => [x.name, x.balance_minor]));
  assert.deepEqual([bal["A"], bal["B"]], [6000, 4000]);
  const legs = s.listTransactions();
  assert.equal(legs.length, 2);
  assert.equal(legs[0]?.type, "transfer");
  const bud = s.createBudget({
    name: "B", currency_code: "USD", limit_minor: 9999, period_start: "2026-03-01", period_end: "2026-03-31",
  });
  (s as unknown as { db: { exec(q: string): void } }).db.exec(`UPDATE transactions SET budget_id = ${bud.id}`);
  assert.equal(s.budgetStatuses()[0]?.spent_minor, 0);
});

test("calendar projects scheduled payments and lists done ones", () => {
  const s = newStore();
  const a = s.createAccount({ name: "A", currency_code: "USD" });
  const b = s.createAccount({ name: "B", currency_code: "USD" });
  s.createTransaction({ account_id: a.id, kind: "income", amount_minor: 500, occurred_on: "2026-03-03" });
  s.createTransfer({ from_account_id: a.id, to_account_id: b.id, amount_minor: 100, occurred_on: "2026-03-04" });
  s.createScheduledPayment({ account_id: a.id, name: "Rent", amount_minor: 900, frequency: "weekly", next_due_on: "2026-02-27" });
  s.createScheduledPayment({ account_id: a.id, name: "Tax", amount_minor: 700, frequency: "once", next_due_on: "2026-03-20" });
  const ev = s.calendar("2026-03-01", "2026-03-31", new Date("2026-03-10T12:00:00Z"));
  const count: Record<string, number> = {};
  for (const e of ev) count[`${e.type}/${e.status}`] = (count[`${e.type}/${e.status}`] ?? 0) + 1;
  assert.deepEqual(count, { "income/done": 1, "transfer/done": 1, "payment/overdue": 1, "payment/scheduled": 4 });
  assert.throws(() => s.calendar("2026-01-01", "2026-12-31"));
});

test("account update, archive and delete", () => {
  const s = newStore();
  const a = s.createAccount({ name: "A", currency_code: "USD", opening_minor: 1000 });
  const u = s.updateAccount(a.id, { name: " Main ", kind: "savings", currency_code: "EUR", opening_minor: 2000 });
  assert.deepEqual([u.name, u.currency_code, u.balance_minor], ["Main", "EUR", 2000]);
  assert.throws(() => s.updateAccount(9999, { name: "x", currency_code: "USD" }), NotFoundError);
  const b = s.createAccount({ name: "B", currency_code: "USD" });
  s.deleteAccount(b.id);
  assert.throws(() => s.deleteAccount(b.id), NotFoundError);

  s.createTransaction({ account_id: a.id, kind: "expense", amount_minor: 500 });
  const p = s.createScheduledPayment({ account_id: a.id, name: "Rent", amount_minor: 100, frequency: "monthly", next_due_on: "2026-03-01" });
  assert.throws(() => s.updateAccount(a.id, { name: "Main", currency_code: "USD" }), InvalidError); // currency locked
  assert.throws(() => s.deleteAccount(a.id), ConflictError);
  assert.throws(() => s.updateAccount(a.id, { name: "Main", currency_code: "EUR", archived: true }), ConflictError);
  s.deleteScheduledPayment(p.id);
  assert.equal(s.updateAccount(a.id, { name: "Main", currency_code: "EUR", opening_minor: 2000, archived: true }).archived, true);
  assert.equal(s.listAccounts().length, 0);
  assert.equal(s.listAllAccounts()[0]?.balance_minor, 1500);
  assert.equal(s.updateAccount(a.id, { name: "Main", currency_code: "EUR", opening_minor: 2000 }).archived, false);
});

test("transaction update/delete, transfers as a pair", () => {
  const s = newStore();
  const usd = s.createAccount({ name: "USD", currency_code: "USD", opening_minor: 10000 });
  const eur = s.createAccount({ name: "EUR", currency_code: "EUR" });
  const bud = s.createBudget({ name: "B", currency_code: "USD", limit_minor: 9999, period_start: "2026-03-01", period_end: "2026-03-31" });
  const tx = s.createTransaction({ account_id: usd.id, kind: "expense", amount_minor: 1000, occurred_on: "2026-03-02" });
  const u = s.updateTransaction(tx.id, {
    account_id: usd.id, budget_id: bud.id, kind: "income", amount_minor: 2500, description: "Refund", occurred_on: "2026-03-09",
  });
  assert.deepEqual([u.kind, u.amount_minor, u.occurred_on, u.budget_id], ["income", 2500, "2026-03-09", bud.id]);
  for (const bad of [
    { account_id: usd.id, kind: "expense", amount_minor: 0 },
    { account_id: usd.id, kind: "transfer", amount_minor: 1 },
    { account_id: usd.id, kind: "expense", amount_minor: 1, occurred_on: "03/02/2026" },
    { account_id: eur.id, budget_id: bud.id, kind: "expense", amount_minor: 1 },
    { account_id: 9999, kind: "expense", amount_minor: 1 },
  ] as const) {
    assert.throws(() => s.updateTransaction(tx.id, bad as never), InvalidError);
  }
  assert.throws(() => s.updateTransaction(9999, { account_id: usd.id, kind: "expense", amount_minor: 1 }), NotFoundError);
  s.deleteTransaction(tx.id);
  assert.throws(() => s.deleteTransaction(tx.id), NotFoundError);

  const b = s.createAccount({ name: "B", currency_code: "USD" });
  s.createTransfer({ from_account_id: usd.id, to_account_id: b.id, amount_minor: 4000, occurred_on: "2026-03-05" });
  const leg = s.listTransactions()[0]!;
  assert.throws(() => s.updateTransaction(leg.id, { account_id: b.id + 1, kind: leg.kind, amount_minor: 1 }), InvalidError);
  s.updateTransaction(leg.id, { amount_minor: 1500, description: "Share", occurred_on: "2026-03-06" });
  const bal = Object.fromEntries(s.listAccounts().map((x) => [x.name, x.balance_minor]));
  assert.deepEqual([bal["USD"], bal["B"]], [8500, 1500]);
  s.deleteTransaction(leg.id);
  assert.equal(s.listTransactions().length, 0);
});

test("deleting an applied payment rewinds the schedule", () => {
  const s = newStore();
  const a = s.createAccount({ name: "A", currency_code: "USD" });
  const m = s.createScheduledPayment({ account_id: a.id, name: "Rent", amount_minor: 900, frequency: "monthly", next_due_on: "2026-03-01" });
  const one = s.createScheduledPayment({ account_id: a.id, name: "Tax", amount_minor: 700, frequency: "once", next_due_on: "2026-03-10" });
  const t1 = s.applyPayment(m.id, "2026-03-01");
  const t2 = s.applyPayment(m.id, "2026-04-01"); // schedule now at 2026-05-01
  const t3 = s.applyPayment(one.id, "2026-03-10");
  const nextOf = (id: number) => s.listScheduledPayments().find((p) => p.id === id)?.next_due_on ?? "(inactive)";
  assert.equal(nextOf(one.id), "(inactive)");
  s.deleteTransaction(t1.id); // older: no rewind
  assert.equal(nextOf(m.id), "2026-05-01");
  s.deleteTransaction(t2.id); // latest: rewinds
  assert.equal(nextOf(m.id), "2026-04-01");
  s.deleteTransaction(t3.id); // one-off reactivates
  assert.equal(nextOf(one.id), "2026-03-10");
});

test("scheduled payment update/delete and stale reminders", () => {
  const s = newStore();
  const a = s.createAccount({ name: "A", currency_code: "USD" });
  const p = s.createScheduledPayment({ account_id: a.id, name: "Rent", amount_minor: 900, frequency: "monthly", next_due_on: "2026-03-10" });
  const base = { account_id: a.id, name: "x", amount_minor: 1, frequency: "monthly", next_due_on: "2026-03-12" } as const;
  const u = s.updateScheduledPayment(p.id, { ...base, name: " Rent 2 ", amount_minor: 950, frequency: "weekly", remind_days_before: 5 });
  assert.deepEqual([u.name, u.frequency], ["Rent 2", "weekly"]);
  for (const bad of [{ name: "" }, { frequency: "daily" }, { next_due_on: "tomorrow" }, { remind_days_before: 99 }, { account_id: 9999 }]) {
    assert.throws(() => s.updateScheduledPayment(p.id, { ...base, ...bad } as never), InvalidError);
  }
  assert.throws(() => s.updateScheduledPayment(9999, base), NotFoundError);

  s.generateReminders(new Date("2026-03-11T00:00:00Z"));
  assert.equal(s.pendingReminders().length, 1);
  s.updateScheduledPayment(p.id, { ...base, next_due_on: "2026-06-01" });
  assert.equal(s.pendingReminders().length, 0); // reminder of the old date is stale

  s.deleteScheduledPayment(p.id); // no history: hard delete
  assert.throws(() => s.deleteScheduledPayment(p.id), NotFoundError);
  const q = s.createScheduledPayment({ ...base, next_due_on: "2026-03-01" });
  s.applyPayment(q.id, "2026-03-01");
  s.deleteScheduledPayment(q.id); // history: deactivated
  assert.equal(s.listScheduledPayments().length, 0);
});

test("kind colors validate hex", () => {
  const s = newStore();
  assert.equal(s.listKindColors().length, 4);
  assert.equal(s.setKindColor("payment", "#112233").color, "#112233");
  for (const bad of ["red", "#12345", "#GGGGGG", "javascript:x"]) assert.throws(() => s.setKindColor("payment", bad));
  assert.throws(() => s.setKindColor("nope", "#112233"));
});

test("reminders are idempotent", () => {
  const s = newStore();
  const a = s.createAccount({ name: "Main", currency_code: "USD" });
  s.createScheduledPayment({ account_id: a.id, name: "Netflix", amount_minor: 1500, next_due_on: "2026-03-10" });
  const now = new Date("2026-03-08T00:00:00Z");
  assert.equal(s.generateReminders(now), 1);
  assert.equal(s.generateReminders(now), 0);
  assert.equal(s.pendingReminders().length, 1);
});
