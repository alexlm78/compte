import { test } from "node:test";
import assert from "node:assert/strict";
import { openDb } from "./db.js";
import { Store, nextDue } from "./store.js";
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
