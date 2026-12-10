import { test } from "node:test";
import assert from "node:assert/strict";
import { openDb } from "./db.js";
import { ConflictError, InvalidError, Store } from "./store.js";
import { convertMinor, formatRate, parseRate } from "./rates.js";
import { banguatClient, parseBanguat } from "./banguat.js";
import { ecbClient, parseEcb } from "./ecb.js";
import { refreshRates } from "./autorates.js";

const migrations = new URL("../../migrations", import.meta.url).pathname;
const newStore = () => new Store(openDb(":memory:", migrations));

const SAMPLE = `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>
<TipoCambioDiaResponse xmlns="http://www.banguat.gob.gt/variables/ws/"><TipoCambioDiaResult>
<CambioDolar><VarDolar><fecha>09/12/2026</fecha><referencia>7.65432</referencia></VarDolar></CambioDolar>
<TotalItems>1</TotalItems></TipoCambioDiaResult></TipoCambioDiaResponse></soap:Body></soap:Envelope>`;

test("rate parse/format", () => {
  assert.equal(parseRate("7.65432"), 765432000);
  assert.equal(parseRate(" 0.5 "), 50000000);
  assert.equal(parseRate("7.12345678"), 712345678);
  for (const bad of ["", "0", "-1", "+1", "abc", "1.123456789", ".5", "1e3", "1,5", "1.2.3", "9999999999"]) {
    assert.throws(() => parseRate(bad), Error, `should reject "${bad}"`);
  }
  assert.equal(formatRate(765432000), "7.65432");
  assert.equal(formatRate(100000000), "1.00");
  assert.equal(formatRate(50000000), "0.50");
});

test("convertMinor rounds half up and honors decimals and inverse", () => {
  const r = parseRate("7.6529");
  assert.equal(convertMinor(10000, 2, 2, r, false), 76529);
  assert.equal(convertMinor(76529, 2, 2, r, true), 10000);
  assert.equal(convertMinor(1, 2, 2, parseRate("7.5"), false), 8); // 0.075 -> 0.08
  assert.equal(convertMinor(1000, 0, 2, parseRate("0.05"), false), 5000); // 0 -> 2 decimals
});

test("banguat response parsing", () => {
  assert.deepEqual(parseBanguat(SAMPLE), { from: "USD", to: "GTQ", rate: "7.65432", rate_date: "2026-12-09" });
  for (const bad of [
    "<html",
    "<VarDolar></VarDolar>",
    SAMPLE.replace("7.65432", "abc"),
    SAMPLE.replace("7.65432", "0"),
    SAMPLE.replace("09/12/2026", "2026-12-09"),
    SAMPLE.replace("09/12/2026", "31/02/2026"),
  ]) {
    assert.throws(() => parseBanguat(bad));
  }
});

test("banguat client sends SOAP request and handles HTTP errors", async () => {
  let seen: { url: string; action: string | null; body: string } | undefined;
  const ok = (async (url: string, init: RequestInit) => {
    seen = { url, action: new Headers(init.headers).get("SOAPAction"), body: String(init.body) };
    return new Response(SAMPLE, { status: 200 });
  }) as unknown as typeof fetch;
  const r = await banguatClient("https://example.test/ws", ok).today();
  assert.equal(r.rate, "7.65432");
  assert.match(seen!.action!, /TipoCambioDia/);
  assert.match(seen!.body, /TipoCambioDia/);

  const down = (async () => new Response("boom", { status: 500 })) as unknown as typeof fetch;
  await assert.rejects(banguatClient("https://example.test/ws", down).today());
});

const ECB_SAMPLE = `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
<Cube><Cube time="2026-12-09"><Cube currency="USD" rate="1.0832"/><Cube currency="JPY" rate="163.45"/><Cube currency="BAD" rate="abc"/></Cube></Cube>
</gesmes:Envelope>`;

test("ecb parsing, client and rate source", async () => {
  const rates = parseEcb(ECB_SAMPLE);
  assert.deepEqual(rates.map((r) => [r.to, r.rate, r.rate_date]), [["USD", "1.0832", "2026-12-09"], ["JPY", "163.45", "2026-12-09"]]);
  assert.throws(() => parseEcb("<html/>"), /no rates/);
  assert.throws(() => parseEcb(ECB_SAMPLE.replace("2026-12-09", "09/12/2026")), /bad date/);
  assert.throws(() => parseEcb(`<Cube><Cube time="2026-12-09"><Cube currency="USD" rate="0"/></Cube></Cube>`), /usable/);

  const ok = (async () => new Response(ECB_SAMPLE, { status: 200 })) as unknown as typeof fetch;
  assert.equal((await ecbClient("https://example.test/ecb", ok).latest()).length, 2);
  const down = (async () => new Response("boom", { status: 500 })) as unknown as typeof fetch;
  await assert.rejects(ecbClient("https://example.test/ecb", down).latest());

  // ecb is a valid history source (migration 0006 relaxed the CHECK)
  const s = newStore();
  const saved = s.saveRate({ from: "EUR", to: "USD", rate: "1.0832", source: "ecb", rate_date: "2026-12-09" });
  assert.equal(saved.source, "ecb");
  assert.throws(() => s.saveRate({ from: "EUR", to: "USD", rate: "1.1", source: "nope" as never }), InvalidError);
});

test("auto rates: opt-in, once a day, no duplicates, retry on failure", async () => {
  const s = newStore();
  assert.deepEqual([s.getSettings().auto_rates_banguat, s.getSettings().auto_rates_ecb], [false, false]);
  let bgCalls = 0, ecbCalls = 0, ecbDown = false;
  let bgRate = "7.6529", bgDate = "2026-12-09";
  const sources = {
    banguat: { today: async () => { bgCalls++; return { from: "USD" as const, to: "GTQ" as const, rate: bgRate, rate_date: bgDate }; } },
    ecb: {
      latest: async () => {
        ecbCalls++;
        if (ecbDown) throw new Error("down");
        return [
          { from: "EUR" as const, to: "USD", rate: "1.0832", rate_date: "2026-12-09" },
          { from: "EUR" as const, to: "JPY", rate: "163.45", rate_date: "2026-12-09" }, // not an app currency
        ];
      },
    },
  };
  const at = (day: number, hour = 12) => new Date(2026, 11, day, hour);

  await refreshRates(s, sources, at(9));
  assert.equal(bgCalls + ecbCalls, 0, "disabled by default");

  // partial update keeps the display currency
  const set = s.setSettings({ auto_rates_banguat: true, auto_rates_ecb: true });
  assert.equal(set.display_currency, "USD");
  await refreshRates(s, sources, at(9));
  assert.equal(s.listRates().length, 2);
  await refreshRates(s, sources, at(9, 18));
  assert.deepEqual([bgCalls, ecbCalls], [1, 1], "once per day");

  await refreshRates(s, sources, at(10)); // same published values: no duplicate rows
  assert.equal(s.listRates().length, 2);
  assert.deepEqual([bgCalls, ecbCalls], [2, 2]);

  bgRate = "7.7"; bgDate = "2026-12-11"; ecbDown = true;
  await refreshRates(s, sources, at(11));
  await refreshRates(s, sources, at(11, 13)); // ecb failed: retried; banguat done
  assert.equal(s.listRates().length, 3);
  assert.deepEqual([bgCalls, ecbCalls], [3, 4]);
  ecbDown = false;
  await refreshRates(s, sources, at(11, 14));
  assert.equal(ecbCalls, 5);
});

test("spending by category: converted, biggest first, uncategorized, no income or transfers", () => {
  const s = newStore();
  const food = s.createCategory({ name: "Food" });
  const fun = s.createCategory({ name: "Fun" });
  const usd = s.createAccount({ name: "USD", currency_code: "USD", opening_minor: 100000 });
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ", opening_minor: 100000 });
  const mxn = s.createAccount({ name: "MXN", currency_code: "MXN", opening_minor: 100000 });
  const mk = (account_id: number, kind: "income" | "expense" | "payment", amount_minor: number, category_id: number | null, occurred_on: string) =>
    s.createTransaction({ account_id, kind, amount_minor, category_id, occurred_on });
  mk(usd.id, "expense", 10000, food.id, "2026-05-02");
  mk(gtq.id, "payment", 76529, food.id, "2026-05-03");
  mk(usd.id, "expense", 5000, fun.id, "2026-05-04");
  mk(usd.id, "expense", 700, null, "2026-05-05");
  mk(usd.id, "income", 99999, food.id, "2026-05-06");
  mk(usd.id, "expense", 99999, food.id, "2026-06-01");
  mk(mxn.id, "expense", 4000, fun.id, "2026-05-07");
  s.saveRate({ from: "USD", to: "GTQ", rate: "7.6529" });
  s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 1000, occurred_on: "2026-05-08" });

  const r = s.spendingByCategory("2026-05-01", "2026-05-31");
  assert.equal(r.total_minor, 25700);
  assert.deepEqual(r.categories.map((c) => [c.name, c.minor]), [["Food", 20000], ["Fun", 5000], ["", 700]]);
  assert.equal(r.categories[0]!.by_currency.length, 2);
  assert.equal(r.categories[2]!.category_id, null);
  assert.deepEqual(r.missing, ["MXN"]);
  assert.throws(() => s.spendingByCategory("2026-05-31", "2026-05-01"), InvalidError);
});

test("csv export: signed decimals, billed amount, formula escaping, balances", () => {
  const s = newStore();
  const usd = s.createAccount({ name: "=cmd|evil", currency_code: "USD", opening_minor: 10000 });
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ" });
  s.saveRate({ from: "USD", to: "GTQ", rate: "7.6529" });
  s.createTransaction({ account_id: usd.id, kind: "income", amount_minor: 5000, occurred_on: "2026-05-02", description: "Pago, con coma" });
  s.createTransaction({ account_id: usd.id, kind: "expense", amount_minor: 1250, occurred_on: "2026-05-03", description: "@sum" });
  s.createTransaction({ account_id: gtq.id, kind: "expense", charged_currency: "USD", charged_minor: 1000, occurred_on: "2026-05-04" });
  s.createTransaction({ account_id: usd.id, kind: "expense", amount_minor: 100, occurred_on: "2026-06-01" });

  const rows = s.exportTransactions(0, "2026-05-01", "2026-05-31");
  assert.equal(rows.length, 4);
  assert.deepEqual([rows[1]![1], rows[1]![4], rows[2]![4], rows[2]![5]], ["'=cmd|evil", "50.00", "-12.50", "'@sum"]);
  assert.deepEqual([rows[3]![2], rows[3]![4], rows[3]![8], rows[3]![9]], ["GTQ", "-76.53", "USD", "-10.00"]);
  assert.equal(s.exportTransactions(gtq.id).length, 2);
  assert.throws(() => s.exportTransactions(0, "nope"), InvalidError);

  const acc = s.exportAccounts();
  assert.deepEqual([acc[1]![3], acc[1]![6], acc[2]![3], acc[2]![6]], ["136.50", "136.50", "-76.53", "-9.99"]);
});

test("period totals convert income and expenses, skip transfers", () => {
  const s = newStore();
  const usd = s.createAccount({ name: "USD", currency_code: "USD", opening_minor: 100000 });
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ", opening_minor: 100000 });
  const mxn = s.createAccount({ name: "MXN", currency_code: "MXN", opening_minor: 100000 });
  const mk = (account_id: number, kind: "income" | "expense" | "payment", amount_minor: number, occurred_on: string) =>
    s.createTransaction({ account_id, kind, amount_minor, occurred_on });
  mk(usd.id, "income", 50000, "2026-05-02");
  mk(usd.id, "expense", 10000, "2026-05-10");
  mk(gtq.id, "payment", 76529, "2026-05-11");
  mk(gtq.id, "income", 153058, "2026-05-12");
  mk(usd.id, "expense", 99999, "2026-06-01");
  mk(mxn.id, "expense", 4000, "2026-05-20");
  s.saveRate({ from: "USD", to: "GTQ", rate: "7.6529" });
  s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 1000, occurred_on: "2026-05-15" });

  const t = s.periodTotals("2026-05-01", "2026-05-31");
  assert.equal(t.currency, "USD");
  assert.equal(t.income_minor, 70000);
  assert.equal(t.expense_minor, 20000);
  assert.equal(t.net_minor, 50000);
  assert.deepEqual(t.missing, ["MXN"]);
  assert.equal(t.by_currency.length, 3);
  assert.throws(() => s.periodTotals("2026-05-31", "2026-05-01"), InvalidError);
});

test("settings and converted summary", () => {
  const s = newStore();
  assert.equal(s.getSettings().display_currency, "USD");
  assert.throws(() => s.setSettings({ display_currency: "ZZZ" }), InvalidError);

  s.createAccount({ name: "USD", currency_code: "USD", opening_minor: 10000 });
  s.createAccount({ name: "GTQ", currency_code: "GTQ", opening_minor: 76529 });
  s.createAccount({ name: "EUR", currency_code: "EUR", opening_minor: 9200 });
  s.createAccount({ name: "MXN", currency_code: "MXN", opening_minor: 5000 });

  let sum = s.summary();
  assert.equal(sum.total_minor, 10000);
  assert.deepEqual(sum.missing, ["EUR", "GTQ", "MXN"]);

  s.saveRate({ from: "USD", to: "GTQ", rate: "7.6529", source: "banguat" });
  s.saveRate({ from: "USD", to: "EUR", rate: "0.92" });
  sum = s.summary();
  assert.equal(sum.total_minor, 30000); // 100 USD + 765.29 GTQ + 92.00 EUR, all worth 100 USD
  assert.deepEqual(sum.missing, ["MXN"]);

  assert.equal(s.setSettings({ display_currency: " gtq " }).display_currency, "GTQ");
  sum = s.summary();
  const eur = sum.accounts.find((a) => a.currency_code === "EUR")!;
  assert.equal(eur.via, "USD");
  assert.equal(eur.converted_minor, 76529);
  assert.equal(sum.total_minor, 76529 * 3);

  assert.throws(() => s.deleteCurrency("GTQ"), ConflictError);
});

test("budgets, scheduled payments, reminders and calendar carry display-currency amounts", () => {
  const s = newStore(); // display currency USD
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ", opening_minor: 1000000 });
  s.saveRate({ from: "USD", to: "GTQ", rate: "7.6529", source: "banguat" });

  const b = s.createBudget({ name: "Food", currency_code: "GTQ", limit_minor: 765290, period_start: "2026-12-01", period_end: "2026-12-31" });
  const same = s.createBudget({ name: "Same", currency_code: "USD", limit_minor: 100, period_start: "2026-12-01", period_end: "2026-12-31" });
  s.createTransaction({ account_id: gtq.id, kind: "expense", amount_minor: 153058, budget_id: b.id, occurred_on: "2026-12-05" });
  const st = s.budgetStatuses();
  const d = st.find((x) => x.id === b.id)!.display!;
  assert.deepEqual([d.currency, d.limit_minor, d.spent_minor, d.remaining_minor], ["USD", 100000, 20000, 80000]);
  assert.equal(st.find((x) => x.id === same.id)!.display, undefined);

  const p = s.createScheduledPayment({ name: "Internet", account_id: gtq.id, amount_minor: 76529, next_due_on: "2026-12-20" });
  const list = s.listScheduledPayments();
  assert.equal(list[0]?.currency_code, "GTQ");
  assert.equal(list[0]?.account_currency, "GTQ");
  assert.equal(list[0]?.display?.minor, 10000);

  const ev = s.calendar("2026-12-01", "2026-12-31", new Date("2026-12-09T00:00:00Z"));
  assert.equal(ev.find((e) => e.scheduled_payment_id === p.id)?.display?.minor, 10000);
  assert.equal(ev.find((e) => e.transaction_id !== undefined)?.display?.minor, 20000);

  s.generateReminders(new Date("2026-12-19T00:00:00Z"));
  const rem = s.pendingReminders();
  assert.equal(rem[0]?.amount_minor, 76529);
  assert.equal(rem[0]?.currency_code, "GTQ");
  assert.equal(rem[0]?.display?.minor, 10000);

  // no rate path: no display, no error
  const mxn = s.createAccount({ name: "MXN", currency_code: "MXN" });
  s.createScheduledPayment({ name: "Peso", account_id: mxn.id, amount_minor: 500, next_due_on: "2026-12-21" });
  assert.equal(s.listScheduledPayments().find((x) => x.name === "Peso")?.display, undefined);
});

test("charge currency on movements and scheduled payments", () => {
  const s = newStore();
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ", opening_minor: 1000000 });
  const bal = () => s.listAccounts().find((a) => a.id === gtq.id)!.balance_minor;

  assert.throws(() => s.createTransaction({ account_id: gtq.id, kind: "expense", charged_currency: "USD", charged_minor: 1000 }), InvalidError);
  assert.throws(() => s.createTransaction({ account_id: gtq.id, kind: "expense", charged_currency: "USD" }), InvalidError);
  assert.equal(s.listRates().length, 0);

  const tx = s.createTransaction({
    account_id: gtq.id, kind: "expense", charged_currency: "USD", charged_minor: 1000, rate: "7.6529",
    rate_source: "banguat", occurred_on: "2026-12-09",
  });
  assert.equal(tx.amount_minor, 7653);
  assert.equal(tx.charged_minor, 1000);
  assert.equal(bal(), 1000000 - 7653);
  assert.equal(s.listRates()[0]?.source, "banguat");
  assert.equal(s.listTransactions(gtq.id)[0]?.charged_currency, "USD");

  // stored rate used when none is given; billed in the account's own currency = plain movement
  assert.equal(s.createTransaction({ account_id: gtq.id, kind: "expense", charged_currency: "USD", charged_minor: 100 }).amount_minor, 765);
  const plain = s.createTransaction({ account_id: gtq.id, kind: "expense", charged_currency: "GTQ", charged_minor: 500 });
  assert.equal(plain.amount_minor, 500);
  assert.equal(plain.charged_currency, null);

  // editing: same amount keeps the billed info, a re-bill recomputes, a changed amount drops it
  const kept = s.updateTransaction(tx.id, { account_id: gtq.id, kind: "expense", amount_minor: tx.amount_minor, occurred_on: "2026-12-09" });
  assert.equal(kept.charged_minor, 1000);
  const re = s.updateTransaction(tx.id, { account_id: gtq.id, kind: "expense", charged_currency: "USD", charged_minor: 2000, rate: "7.7" });
  assert.equal(re.amount_minor, 15400);
  assert.equal(re.charged_minor, 2000);
  const dropped = s.updateTransaction(tx.id, { account_id: gtq.id, kind: "expense", amount_minor: 9999, occurred_on: "2026-12-09" });
  assert.equal(dropped.charged_currency, null);

  // scheduled payment billed in USD from the GTQ account
  const p = s.createScheduledPayment({ name: "SaaS", account_id: gtq.id, amount_minor: 2000, currency_code: " usd ", next_due_on: "2026-12-20" });
  assert.equal(p.currency_code, "USD");
  assert.equal(p.account_currency, "GTQ");
  assert.throws(() => s.createScheduledPayment({ name: "Bad", account_id: gtq.id, amount_minor: 1, currency_code: "ZZZ", next_due_on: "2026-12-20" }), InvalidError);
  assert.equal(s.createScheduledPayment({ name: "Plain", account_id: gtq.id, amount_minor: 100, currency_code: "GTQ", next_due_on: "2026-12-21" }).currency_code, "GTQ");

  const before = bal();
  const applied = s.applyPayment(p.id, "2026-12-20", "7.8", "manual");
  assert.equal(applied.amount_minor, 15600);
  assert.equal(applied.charged_minor, 2000);
  assert.equal(bal(), before - 15600);
  assert.equal(s.applyPayment(p.id, "2027-01-20").amount_minor, 15600); // newest stored rate

  // can't delete or re-scale a currency payments/movements are billed in
  assert.throws(() => s.deleteCurrency("USD"), ConflictError);
  assert.throws(() => s.updateCurrency("USD", { name: "US Dollar", minor_unit: 0 }), ConflictError);
});

test("rates CRUD and cross-currency transfers", () => {
  const s = newStore();
  const usd = s.createAccount({ name: "USD", currency_code: "USD", opening_minor: 100000 });
  const gtq = s.createAccount({ name: "GTQ", currency_code: "GTQ" });
  const bal = (id: number) => s.listAccounts().find((a) => a.id === id)!.balance_minor;
  const day = "2026-12-09";

  assert.throws(() => s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 10000 }), InvalidError);
  assert.throws(
    () => s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 10000, rate: "abc" }),
    InvalidError,
  );
  assert.throws(
    () => s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 10000, rate: "7.5", rate_source: "x" as "manual" }),
    InvalidError,
  );
  assert.equal(s.listRates().length, 0);

  const t = s.createTransfer({
    from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 10000, rate: "7.6529", rate_source: "banguat", occurred_on: day,
  });
  assert.equal(t.to_amount_minor, 76529);
  assert.equal(t.rate, "7.6529");
  assert.equal(bal(usd.id), 90000);
  assert.equal(bal(gtq.id), 76529);
  const rates = s.listRates();
  assert.equal(rates.length, 1);
  assert.equal(rates[0]?.source, "banguat");

  // stored rate is used when none is given; the reverse direction uses the inverse
  const back = s.createTransfer({ from_account_id: gtq.id, to_account_id: usd.id, amount_minor: 76529, occurred_on: day });
  assert.equal(back.to_amount_minor, 10000);
  assert.equal(back.rate_source, "banguat");
  const again = s.createTransfer({ from_account_id: usd.id, to_account_id: gtq.id, amount_minor: 100, occurred_on: day });
  assert.equal(again.to_amount_minor, 765);

  // editing one leg of a cross-currency transfer changes only that leg's amount
  const incomeLeg = s.listTransactions(gtq.id).find((x) => x.transfer_group === t.transfer_group)!;
  s.updateTransaction(incomeLeg.id, { amount_minor: 76000, description: "ajustado", occurred_on: day });
  const expenseLeg = s.listTransactions(usd.id).find((x) => x.transfer_group === t.transfer_group)!;
  assert.equal(expenseLeg.amount_minor, 10000);
  assert.equal(expenseLeg.description, "ajustado");

  // manual save ignores nothing odd: validation
  assert.throws(() => s.saveRate({ from: "USD", to: "USD", rate: "1" }), InvalidError);
  assert.throws(() => s.saveRate({ from: "USD", to: "ZZZ", rate: "1" }), InvalidError);
  assert.throws(() => s.saveRate({ from: "USD", to: "EUR", rate: "0" }), InvalidError);

  // currency in use can't be deleted; once free, its rates go with it
  assert.throws(() => s.deleteCurrency("GTQ"), ConflictError);
  for (const id of [usd.id, gtq.id]) for (const x of s.listTransactions(id)) {
    try { s.deleteTransaction(x.id); } catch { /* the pair may already be gone */ }
  }
  s.deleteAccount(gtq.id);
  s.deleteCurrency("GTQ");
  assert.equal(s.listRates().length, 0);
});
