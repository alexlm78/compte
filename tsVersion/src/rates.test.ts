import { test } from "node:test";
import assert from "node:assert/strict";
import { openDb } from "./db.js";
import { ConflictError, InvalidError, Store } from "./store.js";
import { convertMinor, formatRate, parseRate } from "./rates.js";
import { banguatClient, parseBanguat } from "./banguat.js";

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
