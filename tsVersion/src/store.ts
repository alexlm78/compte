// Data access layer: the TypeScript twin of internal/store in the Go version.
import { randomBytes } from "node:crypto";
import type { DB } from "./db.js";
import { RATE_SCALE, convertMinor, formatRate, parseRate } from "./rates.js";
import { formatMoney } from "./money.js";

const MAX_CALENDAR_DAYS = 70;

// ---- Types ----
// A union of string literals is TS's idiomatic "enum": the compiler rejects anything else.
export type TxKind = "expense" | "income" | "payment";
export type Frequency = "once" | "weekly" | "monthly" | "yearly";

export interface Account {
  id: number;
  name: string;
  kind: string;
  currency_code: string;
  opening_minor: number;
  balance_minor: number;
  archived: boolean;
}

export interface Transaction {
  id: number;
  account_id: number;
  category_id: number | null; // `| null` mirrors Go's *int64
  budget_id: number | null;
  kind: TxKind;
  amount_minor: number;
  description: string;
  occurred_on: string;
  /** Read-only: shared by both legs of a transfer. */
  transfer_group?: string | null;
  /** Display type: payment | expense | income | transfer. */
  type?: DisplayType;
  /**
   * Billed in another currency than the account's. In: charged_currency + charged_minor (amount
   * in that currency; amount_minor is then computed) and an optional rate/rate_source, else the
   * latest stored rate. Out: the original billed amount; amount_minor stays in the account's currency.
   */
  charged_currency?: string | null;
  charged_minor?: number | null;
  rate?: string;
  rate_source?: "manual" | "banguat" | "ecb";
}

export type DisplayType = TxKind | "transfer";

/** One amount in the display currency; absent when already in it or no rate path exists. */
export interface AmountDisplay {
  currency: string;
  minor: number;
  via?: string;
}

export interface Transfer {
  from_account_id: number;
  to_account_id: number;
  amount_minor: number;
  description?: string;
  occurred_on?: string;
  transfer_group?: string;
  /** Cross-currency only. In: rate (to per 1 from) and rate_source. Out: rate applied, amount received. */
  rate?: string;
  rate_source?: "manual" | "banguat" | "ecb";
  to_amount_minor?: number;
}

/** Stored rate: `rate` is units of `to` per 1 `from`; `rate_e8` is the same ×1e8 (internal). */
export interface ExchangeRate {
  id: number;
  from: string;
  to: string;
  rate: string;
  source: "manual" | "banguat" | "ecb";
  rate_date: string;
  rate_e8: number;
}

export type RateInput = Pick<ExchangeRate, "from" | "to" | "rate" | "source" | "rate_date">;

function withRate(r: ExchangeRate): ExchangeRate {
  return { ...r, rate: formatRate(r.rate_e8) };
}

export interface KindColor {
  kind: DisplayType;
  color: string;
}

export interface CalendarEvent {
  date: string;
  type: DisplayType;
  status: "done" | "scheduled" | "overdue";
  title: string;
  amount_minor: number;
  currency_code: string;
  account_id: number;
  transaction_id?: number;
  scheduled_payment_id?: number;
  display?: AmountDisplay;
}

export interface ScheduledPayment {
  id: number;
  account_id: number;
  category_id: number | null;
  name: string;
  amount_minor: number;
  frequency: Frequency;
  next_due_on: string;
  remind_days_before: number;
  active: number; // SQLite has no boolean: 0 | 1
  /** Billing currency of amount_minor. Input: omitted = the account's. Output: always the effective one. */
  currency_code?: string;
  /** Read-only: the account's own currency, and the amount in the display currency. */
  account_currency?: string;
  display?: AmountDisplay;
}

export interface Reminder {
  id: number;
  scheduled_payment_id: number;
  name: string;
  due_on: string;
  remind_on: string;
  amount_minor: number;
  currency_code: string;
  display?: AmountDisplay;
}

export interface Category {
  id: number;
  name: string;
}

export interface Budget {
  id: number;
  name: string;
  category_id: number | null;
  currency_code: string;
  limit_minor: number;
  period_start: string;
  period_end: string;
}

// `extends` = Go's struct embedding (BudgetStatus embeds Budget).
export interface BudgetStatus extends Budget {
  category_name: string | null;
  spent_minor: number;
  remaining_minor: number;
  over: boolean;
  /** Same figures in the display currency; absent when already in it or no rate path exists. */
  display?: { currency: string; limit_minor: number; spent_minor: number; remaining_minor: number; via?: string };
}

export interface User {
  id: number;
  email: string;
  password_hash: string;
}

// RFC3339 UTC without milliseconds, to compare as text like the Go version does.
const isoSeconds = (d: Date) => d.toISOString().replace(/\.\d{3}Z$/, "Z");

// Custom error class: the HTTP layer maps it to 400 (Go used errors.Is(ErrInvalid)).
export class InvalidError extends Error {}
export class NotFoundError extends Error {}
/** Valid request, but the current state forbids it (e.g. deleting something in use) -> 409. */
export class ConflictError extends Error {}

export interface Settings {
  display_currency: string;
  /** Refresh the official rates once a day in the background (opt-in per source). */
  auto_rates_banguat: boolean;
  auto_rates_ecb: boolean;
}

interface Converter {
  target: string;
  toDisplay(amount: number, from: string): { minor: number; via?: string } | null;
  display(amount: number, from: string): AmountDisplay | undefined;
}

export interface SummaryAccount {
  id: number;
  name: string;
  currency_code: string;
  balance_minor: number;
  /** null when there is no rate path to the display currency */
  converted_minor: number | null;
  /** intermediate currency, when the conversion needed two hops */
  via?: string;
}

export interface Summary {
  currency: string;
  total_minor: number; // sum of the accounts that could be converted
  accounts: SummaryAccount[];
  missing: string[]; // currencies with no rate path; their accounts are left out of the total
}

export interface CategorySpending {
  category_id: number | null; // null = movements without a category
  name: string;
  minor: number; // in the display currency
  by_currency: Array<{ currency_code: string; minor: number }>;
}

export interface Spending {
  from: string;
  to: string;
  currency: string;
  total_minor: number;
  categories: CategorySpending[];
  missing: string[];
}

export interface CurrencyFlow {
  currency_code: string;
  income_minor: number;
  expense_minor: number; // expenses and payments
}

export interface PeriodTotals {
  from: string;
  to: string;
  currency: string;
  income_minor: number;
  expense_minor: number;
  net_minor: number;
  by_currency: CurrencyFlow[];
  missing: string[];
}

/** Currency plus how much of the app uses it. */
export interface CurrencyRow {
  code: string;
  name: string;
  minor_unit: number;
  accounts: number;
  budgets: number;
  scheduled: number;
  transactions: number;
  /** payments and movements billed in this currency while paid from an account in another */
  charges: number;
}

/** Neutralizes spreadsheet formula injection: a text cell starting with = + - @ (or tab/CR) gets a leading '. */
export const safeCell = (s: string): string => (/^[=+\-@\t\r]/.test(s) ? `'${s}` : s);

const validDate = (d?: string): d is string =>
  !!d && /^\d{4}-\d{2}-\d{2}$/.test(d) && !Number.isNaN(Date.parse(d));

const today = () => new Date().toISOString().slice(0, 10);

export class Store {
  constructor(private readonly db: DB) {}

  // ---- users & sessions ----
  userByEmail(email: string): User | undefined {
    return this.db.prepare("SELECT id, email, password_hash FROM users WHERE email = ?").get(email) as
      | User
      | undefined;
  }

  createSession(userId: number, tokenHash: string, expires: Date): void {
    this.db
      .prepare("INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?,?,?)")
      .run(tokenHash, userId, isoSeconds(expires));
  }

  userBySession(tokenHash: string, now = new Date()): User | undefined {
    return this.db
      .prepare(
        `SELECT u.id, u.email, u.password_hash FROM sessions s JOIN users u ON u.id = s.user_id
         WHERE s.token_hash = ? AND s.expires_at > ?`,
      )
      .get(tokenHash, isoSeconds(now)) as User | undefined;
  }

  /** New hash + revoke every session of the user except `keepTokenHash`, atomically. */
  changePassword(userId: number, newHash: string, keepTokenHash: string): void {
    this.db.exec("BEGIN");
    try {
      this.db.prepare("UPDATE users SET password_hash = ? WHERE id = ?").run(newHash, userId);
      this.db.prepare("DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?").run(userId, keepTokenHash);
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  deleteSession(tokenHash: string): void {
    this.db.prepare("DELETE FROM sessions WHERE token_hash = ?").run(tokenHash);
  }

  purgeExpiredSessions(now = new Date()): void {
    this.db.prepare("DELETE FROM sessions WHERE expires_at <= ?").run(isoSeconds(now));
  }

  // ---- currencies ----
  private static readonly CURRENCY_SELECT = `
    SELECT c.code, c.name, c.minor_unit,
      (SELECT COUNT(*) FROM accounts a WHERE a.currency_code = c.code) AS accounts,
      (SELECT COUNT(*) FROM budgets b WHERE b.currency_code = c.code) AS budgets,
      (SELECT COUNT(*) FROM scheduled_payments p JOIN accounts a ON a.id = p.account_id
         WHERE a.currency_code = c.code) AS scheduled,
      (SELECT COUNT(*) FROM transactions t JOIN accounts a ON a.id = t.account_id
         WHERE a.currency_code = c.code) AS transactions,
      (SELECT COUNT(*) FROM scheduled_payments p WHERE p.currency_code = c.code)
        + (SELECT COUNT(*) FROM transactions t WHERE t.charged_currency = c.code) AS charges
    FROM currencies c`;

  listCurrencies(): CurrencyRow[] {
    return this.db.prepare(Store.CURRENCY_SELECT + " ORDER BY c.code").all() as unknown as CurrencyRow[];
  }

  private getCurrency(code: string): CurrencyRow {
    const row = this.db.prepare(Store.CURRENCY_SELECT + " WHERE c.code = ?").get(code) as unknown as
      | CurrencyRow
      | undefined;
    if (!row) throw new NotFoundError("not found");
    return row;
  }

  /** minor_unit must be given explicitly: 0 decimals (JPY) is valid, so no default. */
  private normalizeCurrency(input: Partial<CurrencyRow>): { name: string; unit: number } {
    const name = (input.name ?? "").trim();
    if (!name || name.length > 60) throw new InvalidError("name required (max 60 chars)");
    const unit = input.minor_unit;
    if (typeof unit !== "number" || !Number.isInteger(unit) || unit < 0 || unit > 4) {
      throw new InvalidError("minor_unit must be between 0 and 4");
    }
    return { name, unit };
  }

  createCurrency(input: Partial<CurrencyRow>): CurrencyRow {
    const code = (input.code ?? "").trim().toUpperCase();
    if (!/^[A-Z]{3}$/.test(code)) throw new InvalidError("code must be 3 letters (ISO 4217)");
    const { name, unit } = this.normalizeCurrency(input);
    if (this.db.prepare("SELECT 1 FROM currencies WHERE code = ?").get(code)) {
      throw new ConflictError(`currency ${code} already exists`);
    }
    this.db.prepare("INSERT INTO currencies (code, name, minor_unit) VALUES (?,?,?)").run(code, name, unit);
    return this.getCurrency(code);
  }

  /** Code never changes. Decimals only while no account or budget uses the currency. */
  updateCurrency(code: string, input: Partial<CurrencyRow>): CurrencyRow {
    const cur = this.getCurrency(code);
    const { name, unit } = this.normalizeCurrency(input);
    if (unit !== cur.minor_unit && cur.accounts + cur.budgets + cur.charges > 0) {
      throw new ConflictError(
        `cannot change decimals: used by ${cur.accounts} accounts, ${cur.budgets} budgets and ${cur.charges} payments/movements billed in it`,
      );
    }
    this.db.prepare("UPDATE currencies SET name = ?, minor_unit = ? WHERE code = ?").run(name, unit, code);
    return this.getCurrency(code);
  }

  deleteCurrency(code: string): void {
    const cur = this.getCurrency(code);
    if (cur.accounts + cur.budgets + cur.charges > 0) {
      throw new ConflictError(
        `currency ${code} is used by ${cur.accounts} accounts, ${cur.budgets} budgets and ${cur.charges} payments/movements billed in it`,
      );
    }
    if (this.getSettings().display_currency === code) {
      throw new ConflictError(`${code} is the display currency; choose another in Propiedades first`);
    }
    // stored exchange rates are reference data: they go with the currency
    this.db.exec("BEGIN");
    try {
      this.db.prepare("DELETE FROM exchange_rates WHERE from_code = ? OR to_code = ?").run(code, code);
      this.db.prepare("DELETE FROM currencies WHERE code = ?").run(code);
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  // ---- exchange rates ----
  /** Validates and stores a rate (history row). */
  saveRate(input: Partial<RateInput>): ExchangeRate {
    const from = (input.from ?? "").trim().toUpperCase();
    const to = (input.to ?? "").trim().toUpperCase();
    if (from === to) throw new InvalidError("from and to currencies must differ");
    let rateE8: number;
    try {
      rateE8 = parseRate(input.rate ?? "");
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
    const source = input.source || "manual";
    if (source !== "manual" && source !== "banguat" && source !== "ecb") throw new InvalidError("source must be manual, banguat or ecb");
    const date = input.rate_date || today();
    if (!validDate(date)) throw new InvalidError("rate_date must be YYYY-MM-DD");
    const n = (this.db.prepare("SELECT COUNT(*) AS n FROM currencies WHERE code IN (?, ?)").get(from, to) as { n: number }).n;
    if (n !== 2) throw new InvalidError("unknown currency");
    const r = this.db
      .prepare("INSERT INTO exchange_rates (from_code, to_code, rate_e8, source, rate_date) VALUES (?,?,?,?,?)")
      .run(from, to, rateE8, source, date);
    return { id: Number(r.lastInsertRowid), from, to, rate: formatRate(rateE8), source, rate_date: date, rate_e8: rateE8 };
  }

  /** History, newest first. rate_e8 is internal and stripped from the API output. */
  listRates(): ExchangeRate[] {
    const rows = this.db
      .prepare(
        `SELECT id, from_code AS "from", to_code AS "to", rate_e8, source, rate_date
         FROM exchange_rates ORDER BY rate_date DESC, id DESC LIMIT 200`,
      )
      .all() as unknown as ExchangeRate[];
    return rows.map(withRate);
  }

  deleteRate(id: number): void {
    const r = this.db.prepare("DELETE FROM exchange_rates WHERE id = ?").run(id);
    if (r.changes === 0) throw new NotFoundError("not found");
  }

  /** Newest stored rate for from→to, or for the reverse pair (inverse = true). Direct wins ties. */
  private latestRate(from: string, to: string): { rate: ExchangeRate; inverse: boolean } | null {
    const q = this.db.prepare(
      `SELECT id, from_code AS "from", to_code AS "to", rate_e8, source, rate_date FROM exchange_rates
       WHERE from_code = ? AND to_code = ? ORDER BY rate_date DESC, id DESC LIMIT 1`,
    );
    const direct = q.get(from, to) as unknown as ExchangeRate | undefined;
    const rev = q.get(to, from) as unknown as ExchangeRate | undefined;
    if (!direct && !rev) return null;
    if (direct && (!rev || direct.rate_date >= rev.rate_date)) return { rate: withRate(direct), inverse: false };
    return { rate: withRate(rev!), inverse: true };
  }

  // ---- accounts ----
  createAccount(input: Partial<Account>): Account {
    if (!input.name || !input.currency_code) throw new InvalidError("name and currency_code required");
    const kind = input.kind ?? "checking";
    const opening = input.opening_minor ?? 0;
    try {
      const r = this.db
        .prepare("INSERT INTO accounts (name, kind, currency_code, opening_minor) VALUES (?,?,?,?)")
        .run(input.name, kind, input.currency_code, opening);
      return {
        id: Number(r.lastInsertRowid),
        name: input.name,
        kind,
        currency_code: input.currency_code,
        opening_minor: opening,
        balance_minor: opening,
        archived: false,
      };
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
  }

  /** Active (non-archived) accounts. */
  listAccounts(): Account[] {
    return this.queryAccounts(false);
  }

  /** Includes archived accounts. */
  listAllAccounts(): Account[] {
    return this.queryAccounts(true);
  }

  private queryAccounts(includeArchived: boolean): Account[] {
    const rows = this.db
      .prepare(
        `SELECT a.id, a.name, a.kind, a.currency_code, a.opening_minor,
                a.opening_minor + COALESCE(SUM(CASE t.kind WHEN 'income' THEN t.amount_minor
                                                           ELSE -t.amount_minor END), 0) AS balance_minor,
                a.archived
         FROM accounts a LEFT JOIN transactions t ON t.account_id = a.id
         WHERE (? = 1 OR a.archived = 0) GROUP BY a.id ORDER BY a.archived, a.name`,
      )
      .all(includeArchived ? 1 : 0) as unknown as (Omit<Account, "archived"> & { archived: number })[];
    return rows.map((r) => ({ ...r, archived: r.archived === 1 })); // SQLite 0/1 -> boolean, like Go
  }

  private getAccount(id: number): Account {
    const a = this.listAllAccounts().find((x) => x.id === id);
    if (!a) throw new NotFoundError("not found");
    return a;
  }

  /** Transactions + scheduled payments (active or not) of an account. */
  private countRefs(accountId: number): number {
    const r = this.db
      .prepare(
        `SELECT (SELECT COUNT(*) FROM transactions WHERE account_id = ?)
              + (SELECT COUNT(*) FROM scheduled_payments WHERE account_id = ?) AS n`,
      )
      .get(accountId, accountId) as { n: number };
    return r.n;
  }

  /** Currency is locked once the account has history; archiving needs no active schedules. */
  updateAccount(id: number, input: Partial<Account>): Account {
    const name = (input.name ?? "").trim();
    if (!name || !input.currency_code) throw new InvalidError("name and currency_code required");
    const cur = this.getAccount(id);
    if (cur.currency_code !== input.currency_code) {
      const n = this.countRefs(id);
      if (n > 0) throw new InvalidError(`cannot change currency: account has ${n} movements or scheduled payments`);
    }
    if (input.archived && !cur.archived) {
      const { n } = this.db
        .prepare("SELECT COUNT(*) AS n FROM scheduled_payments WHERE account_id = ? AND active = 1")
        .get(id) as { n: number };
      if (n > 0) throw new ConflictError(`account has ${n} active scheduled payments; remove them first`);
    }
    try {
      this.db
        .prepare("UPDATE accounts SET name=?, kind=?, currency_code=?, opening_minor=?, archived=? WHERE id=?")
        .run(name, input.kind || "checking", input.currency_code, input.opening_minor ?? 0, input.archived ? 1 : 0, id);
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
    return this.getAccount(id);
  }

  /** Only accounts with no history can be deleted; otherwise archive instead. */
  deleteAccount(id: number): void {
    this.getAccount(id);
    const n = this.countRefs(id);
    if (n > 0) throw new ConflictError(`account has ${n} movements or scheduled payments; archive it instead`);
    this.db.prepare("DELETE FROM accounts WHERE id = ?").run(id);
  }

  // ---- transactions ----
  /** A transaction linked to a budget must use the same currency as that budget. */
  private checkBudgetCurrency(accountId: number, budgetId: number | null | undefined): void {
    if (budgetId == null) return;
    const row = this.db
      .prepare(
        `SELECT a.currency_code AS acc, b.currency_code AS bud
         FROM accounts a, budgets b WHERE a.id = ? AND b.id = ?`,
      )
      .get(accountId, budgetId) as { acc: string; bud: string } | undefined;
    if (!row) throw new InvalidError("unknown account or budget");
    if (row.acc !== row.bud) {
      throw new InvalidError(`account currency ${row.acc} differs from budget currency ${row.bud}`);
    }
  }

  /**
   * Converts a billed amount (in `charged`) to the currency of the account. Uses the typed
   * rate or else the newest stored one (inverse if needed). Reads rates: call it outside BEGIN/COMMIT.
   */
  private convertCharge(
    accountId: number, charged: string, chargedMinor: number, rate: string | undefined,
    rateSource: string | undefined, date: string,
  ): { accountMinor: number; charged: boolean; rate: string; source: string; newRate: RateInput | null } {
    if (!Number.isInteger(chargedMinor) || chargedMinor <= 0) throw new InvalidError("charged_minor must be > 0");
    const code = charged.trim().toUpperCase();
    const acc = this.db
      .prepare(
        `SELECT a.currency_code AS cur, c.minor_unit AS unit FROM accounts a
         JOIN currencies c ON c.code = a.currency_code WHERE a.id = ?`,
      )
      .get(accountId) as { cur: string; unit: number } | undefined;
    if (!acc) throw new InvalidError("unknown account");
    if (code === acc.cur) return { accountMinor: chargedMinor, charged: false, rate: "", source: "", newRate: null };
    const ch = this.db.prepare("SELECT minor_unit AS unit FROM currencies WHERE code = ?").get(code) as
      | { unit: number }
      | undefined;
    if (!ch) throw new InvalidError(`unknown currency "${code}"`);

    let rateE8: number;
    let inverse = false;
    let source: "manual" | "banguat" | "ecb";
    let newRate: RateInput | null = null;
    if ((rate ?? "").trim() !== "") {
      try {
        rateE8 = parseRate(rate!);
      } catch (e) {
        throw new InvalidError((e as Error).message);
      }
      source = (rateSource || "manual") as "manual" | "banguat" | "ecb";
      if (source !== "manual" && source !== "banguat" && source !== "ecb") throw new InvalidError("rate_source must be manual, banguat or ecb");
      newRate = { from: code, to: acc.cur, rate: rate!, source, rate_date: date };
    } else {
      const stored = this.latestRate(code, acc.cur);
      if (!stored) throw new InvalidError(`no exchange rate for ${code} → ${acc.cur}; provide rate`);
      rateE8 = stored.rate.rate_e8;
      inverse = stored.inverse;
      source = stored.rate.source;
    }
    let accountMinor: number;
    try {
      accountMinor = convertMinor(chargedMinor, ch.unit, acc.unit, rateE8, inverse);
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
    if (accountMinor <= 0) throw new InvalidError(`amount is too small to convert to ${acc.cur}`);
    const shown = inverse ? Math.floor((RATE_SCALE * RATE_SCALE + rateE8 / 2) / rateE8) : rateE8;
    return { accountMinor, charged: true, rate: formatRate(shown), source, newRate };
  }

  /** Resolves a transaction's billed currency in place; returns a rate worth remembering, if any. */
  private applyCharge(t: Partial<Transaction>): RateInput | null {
    if (!t.charged_currency || !t.charged_currency.trim()) {
      t.charged_currency = null;
      t.charged_minor = null;
      delete t.rate;
      delete t.rate_source;
      return null;
    }
    const conv = this.convertCharge(
      t.account_id ?? 0, t.charged_currency, t.charged_minor ?? 0, t.rate, t.rate_source, t.occurred_on ?? today(),
    );
    t.amount_minor = conv.accountMinor;
    if (!conv.charged) {
      t.charged_currency = null;
      t.charged_minor = null;
      delete t.rate;
      delete t.rate_source;
      return null;
    }
    t.charged_currency = t.charged_currency.trim().toUpperCase();
    t.rate = conv.rate;
    t.rate_source = conv.source as "manual" | "banguat" | "ecb";
    return conv.newRate;
  }

  private getTransaction(id: number): Transaction {
    const t = this.db
      .prepare(
        `SELECT id, account_id, category_id, budget_id, kind, amount_minor, description, occurred_on,
                transfer_group, CASE WHEN transfer_group IS NOT NULL THEN 'transfer' ELSE kind END AS type,
                charged_currency, charged_minor
         FROM transactions WHERE id = ?`,
      )
      .get(id) as unknown as Transaction | undefined;
    if (!t) throw new NotFoundError("not found");
    return t;
  }

  /** Transfer legs are edited as a pair: only amount, date and description can change. */
  updateTransaction(id: number, input: Partial<Transaction>): Transaction {
    const cur = this.getTransaction(id);
    // With a billed currency the account-currency amount is computed from charged_minor.
    const billed = !cur.transfer_group && !!input.charged_currency?.trim();
    let amount = input.amount_minor ?? 0;
    if (!billed && (!Number.isInteger(amount) || amount <= 0)) throw new InvalidError("amount_minor must be > 0");
    const date = input.occurred_on || cur.occurred_on;
    if (!validDate(date)) throw new InvalidError("occurred_on must be YYYY-MM-DD");

    if (cur.transfer_group) {
      if ((input.account_id && input.account_id !== cur.account_id) || (input.kind && input.kind !== cur.kind)) {
        throw new InvalidError("a transfer's accounts can't be changed; delete it and create a new one");
      }
      // Same currency: both legs carry the same amount. Different currencies: the
      // amount belongs to this leg only; description and date still apply to both.
      const currencies = (
        this.db
          .prepare(
            `SELECT COUNT(DISTINCT a.currency_code) AS n FROM transactions t
             JOIN accounts a ON a.id = t.account_id WHERE t.transfer_group = ?`,
          )
          .get(cur.transfer_group) as { n: number }
      ).n;
      this.db.exec("BEGIN");
      try {
        if (currencies > 1) this.db.prepare("UPDATE transactions SET amount_minor=? WHERE id=?").run(amount, id);
        else this.db.prepare("UPDATE transactions SET amount_minor=? WHERE transfer_group=?").run(amount, cur.transfer_group);
        this.db
          .prepare("UPDATE transactions SET description=?, occurred_on=? WHERE transfer_group=?")
          .run(input.description ?? "", date, cur.transfer_group);
        this.db.exec("COMMIT");
      } catch (e) {
        this.db.exec("ROLLBACK");
        throw e;
      }
      return this.getTransaction(id);
    }

    const kind = input.kind;
    if (kind !== "expense" && kind !== "income" && kind !== "payment") {
      throw new InvalidError("kind must be expense, income or payment");
    }
    const accountId = input.account_id ?? 0;
    this.checkBudgetCurrency(accountId, input.budget_id);

    // Billed currency: recompute when asked for. Otherwise the original billed amount is
    // kept only while it is still true (same account and same account-currency amount).
    let chargedCurrency: string | null = null;
    let chargedMinor: number | null = null;
    let newRate: RateInput | null = null;
    if (billed) {
      const work: Partial<Transaction> = { ...input, account_id: accountId, occurred_on: date };
      newRate = this.applyCharge(work);
      amount = work.amount_minor!;
      chargedCurrency = work.charged_currency ?? null;
      chargedMinor = work.charged_minor ?? null;
    } else if (cur.charged_currency && amount === cur.amount_minor && accountId === cur.account_id) {
      chargedCurrency = cur.charged_currency;
      chargedMinor = cur.charged_minor ?? null;
    }
    this.db.exec("BEGIN");
    try {
      this.db
        .prepare(
          `UPDATE transactions SET account_id=?, category_id=?, budget_id=?, kind=?,
                  amount_minor=?, description=?, occurred_on=?, charged_currency=?, charged_minor=? WHERE id=?`,
        )
        .run(accountId, input.category_id ?? null, input.budget_id ?? null, kind, amount, input.description ?? "", date,
          chargedCurrency, chargedMinor, id);
      if (newRate) this.saveRate(newRate);
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      if (e instanceof InvalidError) throw e;
      throw new InvalidError((e as Error).message);
    }
    return this.getTransaction(id);
  }

  /**
   * Both legs of a transfer go together. If it came from applying a scheduled payment, the
   * application is removed and the schedule rewinds to that due date (when it was the latest).
   */
  deleteTransaction(id: number): void {
    const cur = this.getTransaction(id);
    this.db.exec("BEGIN");
    try {
      if (cur.transfer_group) {
        this.db.prepare("DELETE FROM transactions WHERE transfer_group = ?").run(cur.transfer_group);
      } else {
        const app = this.db
          .prepare("SELECT scheduled_payment_id AS sp, due_on FROM payment_applications WHERE transaction_id = ?")
          .get(id) as { sp: number; due_on: string } | undefined;
        if (app) {
          this.db.prepare("DELETE FROM payment_applications WHERE transaction_id = ?").run(id);
          const sp = this.db
            .prepare("SELECT frequency, next_due_on, active FROM scheduled_payments WHERE id = ?")
            .get(app.sp) as { frequency: Frequency; next_due_on: string; active: number } | undefined;
          if (sp) {
            const [next] = nextDue(app.due_on, sp.frequency);
            const latest = sp.frequency === "once" ? sp.active === 0 : sp.next_due_on === next;
            if (latest) {
              this.db.prepare("UPDATE scheduled_payments SET next_due_on = ?, active = 1 WHERE id = ?").run(app.due_on, app.sp);
            }
          }
        }
        this.db.prepare("DELETE FROM transactions WHERE id = ?").run(id);
      }
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  createTransaction(input: Partial<Transaction>): Transaction {
    const billed = !!input.charged_currency?.trim();
    if (!billed && (!input.amount_minor || input.amount_minor <= 0)) throw new InvalidError("amount_minor must be > 0");
    this.checkBudgetCurrency(input.account_id ?? 0, input.budget_id);
    const work: Partial<Transaction> = { ...input, occurred_on: input.occurred_on ?? today() };
    const newRate = this.applyCharge(work); // converts to the account's currency; before BEGIN (reads rates)
    const t = {
      account_id: work.account_id ?? 0,
      category_id: work.category_id ?? null,
      budget_id: work.budget_id ?? null,
      kind: work.kind ?? "expense",
      amount_minor: work.amount_minor ?? 0,
      description: work.description ?? "",
      occurred_on: work.occurred_on!,
      charged_currency: work.charged_currency ?? null,
      charged_minor: work.charged_minor ?? null,
    };
    // Joins the caller's transaction (applyPayment) or opens its own.
    const own = !this.db.isTransaction;
    if (own) this.db.exec("BEGIN");
    try {
      const r = this.db
        .prepare(
          `INSERT INTO transactions (account_id, category_id, budget_id, kind, amount_minor, description, occurred_on,
                                     charged_currency, charged_minor)
           VALUES (?,?,?,?,?,?,?,?,?)`,
        )
        .run(t.account_id, t.category_id, t.budget_id, t.kind, t.amount_minor, t.description, t.occurred_on,
          t.charged_currency, t.charged_minor);
      if (newRate) this.saveRate(newRate);
      if (own) this.db.exec("COMMIT");
      const out: Transaction = { id: Number(r.lastInsertRowid), ...t, type: t.kind };
      if (work.rate) Object.assign(out, { rate: work.rate, rate_source: work.rate_source });
      return out;
    } catch (e) {
      if (own) this.db.exec("ROLLBACK");
      if (e instanceof InvalidError) throw e;
      throw new InvalidError((e as Error).message);
    }
  }

  listTransactions(accountId = 0, limit = 100): Transaction[] {
    return this.listTransactionsRange(accountId, "", "", limit);
  }

  /** Newest first. from/to (YYYY-MM-DD, inclusive) are optional. */
  listTransactionsRange(accountId = 0, from = "", to = "", limit = 100): Transaction[] {
    const lim = limit > 0 && limit <= 500 ? limit : 100;
    return this.db
      .prepare(
        `SELECT id, account_id, category_id, budget_id, kind, amount_minor, description, occurred_on,
                transfer_group, CASE WHEN transfer_group IS NOT NULL THEN 'transfer' ELSE kind END AS type,
                charged_currency, charged_minor
         FROM transactions
         WHERE (? = 0 OR account_id = ?) AND (? = '' OR occurred_on >= ?) AND (? = '' OR occurred_on <= ?)
         ORDER BY occurred_on DESC, id DESC LIMIT ?`,
      )
      .all(accountId, accountId, from, from, to, to, lim) as unknown as Transaction[];
  }

  // ---- transfers ----
  /**
   * Two linked transactions (expense out, income in), atomic. Between accounts of
   * different currencies the received amount is converted with `rate` (typed or
   * from Banguat) or, if omitted, the latest stored rate for the pair.
   */
  createTransfer(input: Partial<Transfer>): Transfer {
    const from = input.from_account_id ?? 0;
    const to = input.to_account_id ?? 0;
    const amount = input.amount_minor ?? 0;
    if (from === to) throw new InvalidError("source and destination accounts must differ");
    if (!Number.isInteger(amount) || amount <= 0) throw new InvalidError("amount_minor must be > 0");
    const row = this.db
      .prepare(
        `SELECT f.currency_code AS fc, fcur.minor_unit AS fu, d.currency_code AS dc, dcur.minor_unit AS du
         FROM accounts f JOIN currencies fcur ON fcur.code = f.currency_code,
              accounts d JOIN currencies dcur ON dcur.code = d.currency_code
         WHERE f.id = ? AND d.id = ? AND f.archived = 0 AND d.archived = 0`,
      )
      .get(from, to) as { fc: string; fu: number; dc: string; du: number } | undefined;
    if (!row) throw new InvalidError("unknown account");
    const date = input.occurred_on || today();
    if (!validDate(date)) throw new InvalidError("occurred_on must be YYYY-MM-DD");

    let toAmount = amount;
    let rate: string | undefined;
    let rateSource: "manual" | "banguat" | "ecb" | undefined;
    let newRate: Partial<RateInput> | null = null; // a typed or fetched rate is kept in the history
    if (row.fc !== row.dc) {
      let rateE8: number;
      let inverse = false;
      if ((input.rate ?? "").trim() !== "") {
        try {
          rateE8 = parseRate(input.rate!);
        } catch (e) {
          throw new InvalidError((e as Error).message);
        }
        rateSource = input.rate_source || "manual";
        if (rateSource !== "manual" && rateSource !== "banguat" && rateSource !== "ecb") throw new InvalidError("rate_source must be manual, banguat or ecb");
        newRate = { from: row.fc, to: row.dc, rate: input.rate!, source: rateSource, rate_date: date };
      } else {
        const stored = this.latestRate(row.fc, row.dc);
        if (!stored) throw new InvalidError(`no exchange rate for ${row.fc} → ${row.dc}; provide rate`);
        rateE8 = stored.rate.rate_e8;
        inverse = stored.inverse;
        rateSource = stored.rate.source;
      }
      try {
        toAmount = convertMinor(amount, row.fu, row.du, rateE8, inverse);
      } catch (e) {
        throw new InvalidError((e as Error).message);
      }
      if (toAmount <= 0) throw new InvalidError(`amount is too small to convert to ${row.dc}`);
      // report as "to per from" whatever the stored direction
      rate = formatRate(inverse ? Math.floor((RATE_SCALE * RATE_SCALE + rateE8 / 2) / rateE8) : rateE8);
    }

    const group = randomBytes(8).toString("hex");
    const desc = input.description || (rate ? `Transferencia ${row.fc}→${row.dc} @ ${rate}` : "Transferencia");
    const insert = this.db.prepare(
      `INSERT INTO transactions (account_id, kind, amount_minor, description, occurred_on, transfer_group)
       VALUES (?,?,?,?,?,?)`,
    );
    this.db.exec("BEGIN");
    try {
      insert.run(from, "expense", amount, desc, date, group);
      insert.run(to, "income", toAmount, desc, date, group);
      if (newRate) this.saveRate(newRate);
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      if (e instanceof InvalidError) throw e;
      throw new InvalidError((e as Error).message);
    }
    const out: Transfer = {
      from_account_id: from, to_account_id: to, amount_minor: amount, description: input.description ?? "",
      occurred_on: date, transfer_group: group,
    };
    if (rate) Object.assign(out, { rate, rate_source: rateSource, to_amount_minor: toAmount });
    else out.to_amount_minor = amount;
    return out;
  }

  // ---- app settings ----
  private setting(key: string): string | undefined {
    return (this.db.prepare("SELECT value FROM app_settings WHERE key = ?").get(key) as { value: string } | undefined)?.value;
  }

  private putSetting(key: string, value: string): void {
    this.db
      .prepare(
        `INSERT INTO app_settings (key, value) VALUES (?, ?)
         ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
      )
      .run(key, value);
  }

  getSettings(): Settings {
    return {
      display_currency: this.setting("display_currency") ?? "USD",
      auto_rates_banguat: this.setting("auto_rates_banguat") === "1",
      auto_rates_ecb: this.setting("auto_rates_ecb") === "1",
    };
  }

  /** Partial update: omitted fields keep their value. */
  setSettings(input: Partial<Settings>): Settings {
    if ((input.display_currency ?? "").trim() !== "") {
      const code = input.display_currency!.trim().toUpperCase();
      const known = this.db.prepare("SELECT 1 FROM currencies WHERE code = ?").get(code);
      if (!known) throw new InvalidError(`unknown currency "${input.display_currency}"`);
      this.putSetting("display_currency", code);
    }
    for (const key of ["auto_rates_banguat", "auto_rates_ecb"] as const) {
      if (typeof input[key] === "boolean") this.putSetting(key, input[key] ? "1" : "0");
    }
    return this.getSettings();
  }

  /** Enabled sources ("banguat", "ecb") that have not refreshed successfully on `day` (YYYY-MM-DD). */
  autoRatesDue(day: string): Array<"banguat" | "ecb"> {
    const set = this.getSettings();
    const due: Array<"banguat" | "ecb"> = [];
    for (const [src, on] of [["banguat", set.auto_rates_banguat], ["ecb", set.auto_rates_ecb]] as const) {
      if (on && this.setting(`last_auto_rates_${src}`) !== day) due.push(src);
    }
    return due;
  }

  markAutoRates(source: string, day: string): void {
    this.putSetting(`last_auto_rates_${source}`, day);
  }

  /**
   * Saves the rate unless the newest stored one for the pair has the same value and date
   * (the ECB and Banguat repeat their last value on weekends). Returns null when skipped.
   */
  saveRateIfNew(input: Partial<RateInput>): ExchangeRate | null {
    const from = (input.from ?? "").trim().toUpperCase();
    const to = (input.to ?? "").trim().toUpperCase();
    const last = this.db
      .prepare(
        `SELECT rate_e8, rate_date FROM exchange_rates WHERE from_code = ? AND to_code = ?
         ORDER BY rate_date DESC, id DESC LIMIT 1`,
      )
      .get(from, to) as { rate_e8: number; rate_date: string } | undefined;
    let e8: number | undefined;
    try {
      e8 = parseRate(input.rate ?? "");
    } catch {
      /* saveRate reports it */
    }
    if (last && last.rate_e8 === e8 && last.rate_date === input.rate_date) return null;
    return this.saveRate(input);
  }

  /**
   * Active account balances converted to the display currency. Rates come from the stored
   * history (newest per pair; inverse derived). With no direct pair, one intermediate
   * currency is tried (EUR→USD→GTQ); USD is the preferred pivot.
   */
  summary(): Summary {
    const conv = this.converter();
    const accounts: SummaryAccount[] = [];
    const missing = new Set<string>();
    let total = 0;
    for (const a of this.listAccounts()) {
      const row: SummaryAccount = {
        id: a.id, name: a.name, currency_code: a.currency_code, balance_minor: a.balance_minor, converted_minor: null,
      };
      const c = conv.toDisplay(a.balance_minor, a.currency_code);
      if (c === null) missing.add(a.currency_code);
      else {
        row.converted_minor = c.minor;
        if (c.via) row.via = c.via;
        total += c.minor;
      }
      accounts.push(row);
    }
    return { currency: conv.target, total_minor: total, accounts, missing: [...missing].sort() };
  }

  /** Converts amounts to the display currency with the stored rates. Build one per request. */
  private converter(): Converter {
    const target = this.getSettings().display_currency;
    const units = new Map(this.listCurrencies().map((c) => [c.code, c.minor_unit]));
    const pivots = [...units.keys()].sort((a, b) => (a === "USD" ? -1 : b === "USD" ? 1 : a < b ? -1 : 1));
    const hop = (amount: number, from: string, to: string): number | null => {
      const r = this.latestRate(from, to);
      if (!r) return null;
      return convertMinor(amount, units.get(from)!, units.get(to)!, r.rate.rate_e8, r.inverse);
    };
    const toDisplay = (amount: number, from: string): { minor: number; via?: string } | null => {
      if (from === target) return { minor: amount };
      const direct = hop(amount, from, target);
      if (direct !== null) return { minor: direct };
      for (const pivot of pivots) {
        if (pivot === from || pivot === target) continue;
        const first = hop(amount, from, pivot);
        if (first === null) continue;
        const second = hop(first, pivot, target);
        if (second !== null) return { minor: second, via: pivot };
      }
      return null;
    };
    return {
      target,
      toDisplay,
      /** undefined when already in the display currency or no rate path exists */
      display(amount, from) {
        if (from === target) return undefined;
        const c = toDisplay(amount, from);
        return c ? { currency: target, minor: c.minor, ...(c.via ? { via: c.via } : {}) } : undefined;
      },
    };
  }

  // ---- kind colors ----
  listKindColors(): KindColor[] {
    return this.db
      .prepare(
        `SELECT kind, color FROM kind_colors
         ORDER BY CASE kind WHEN 'payment' THEN 1 WHEN 'expense' THEN 2 WHEN 'income' THEN 3 ELSE 4 END`,
      )
      .all() as unknown as KindColor[];
  }

  setKindColor(kind: string, color: string): KindColor {
    if (!/^#[0-9a-fA-F]{6}$/.test(color)) throw new InvalidError("color must look like #RRGGBB");
    const r = this.db.prepare("UPDATE kind_colors SET color = ? WHERE kind = ?").run(color, kind);
    if (r.changes === 0) throw new NotFoundError("not found");
    return { kind: kind as DisplayType, color };
  }

  // ---- CSV export ----
  /**
   * Rows (header first) for the movements in [from, to] (both optional). Amounts are decimal and
   * signed from the account's point of view (expenses/payments negative). Oldest first.
   * Text cells starting with = + - @ are prefixed with ' (spreadsheet formula injection).
   */
  exportTransactions(accountId = 0, from = "", to = ""): string[][] {
    if ((from && !validDate(from)) || (to && !validDate(to))) throw new InvalidError("from/to must be YYYY-MM-DD");
    const rows = this.db
      .prepare(
        `SELECT t.occurred_on, a.name AS account, a.currency_code, c.minor_unit,
                CASE WHEN t.transfer_group IS NOT NULL THEN 'transfer' ELSE t.kind END AS type,
                t.kind, t.amount_minor, t.description,
                COALESCE(cat.name, '') AS category, COALESCE(b.name, '') AS budget,
                t.charged_currency, t.charged_minor, cc.minor_unit AS charged_unit, t.transfer_group
         FROM transactions t
         JOIN accounts a ON a.id = t.account_id
         JOIN currencies c ON c.code = a.currency_code
         LEFT JOIN categories cat ON cat.id = t.category_id
         LEFT JOIN budgets b ON b.id = t.budget_id
         LEFT JOIN currencies cc ON cc.code = t.charged_currency
         WHERE (? = 0 OR t.account_id = ?) AND (? = '' OR t.occurred_on >= ?) AND (? = '' OR t.occurred_on <= ?)
         ORDER BY t.occurred_on, t.id`,
      )
      .all(accountId, accountId, from, from, to, to) as unknown as Array<Record<string, string | number | null>>;
    const out: string[][] = [[
      "date", "account", "currency", "type", "amount", "description", "category", "budget",
      "charged_currency", "charged_amount", "transfer_group",
    ]];
    for (const r of rows) {
      const sign = r.kind === "income" ? 1 : -1;
      const charged = r.charged_currency !== null && r.charged_minor !== null;
      out.push([
        String(r.occurred_on), safeCell(String(r.account)), String(r.currency_code), String(r.type),
        formatMoney(sign * Number(r.amount_minor), Number(r.minor_unit)),
        safeCell(String(r.description ?? "")), safeCell(String(r.category)), safeCell(String(r.budget)),
        charged ? String(r.charged_currency) : "",
        charged ? formatMoney(sign * Number(r.charged_minor), Number(r.charged_unit)) : "",
        r.transfer_group === null ? "" : String(r.transfer_group),
      ]);
    }
    return out;
  }

  /** Rows (header first): balances per account, plus the display-currency equivalent when a rate path exists. */
  exportAccounts(): string[][] {
    const conv = this.converter();
    const units = new Map(this.listCurrencies().map((c) => [c.code, c.minor_unit]));
    const out: string[][] = [["account", "type", "currency", "balance", "archived", "display_currency", "balance_in_display_currency"]];
    for (const a of this.listAllAccounts()) {
      const shown = conv.toDisplay(a.balance_minor, a.currency_code);
      out.push([
        safeCell(a.name), a.kind, a.currency_code, formatMoney(a.balance_minor, units.get(a.currency_code)),
        String(a.archived), conv.target, shown ? formatMoney(shown.minor, units.get(conv.target)) : "",
      ]);
    }
    return out;
  }

  // ---- spending by category ----
  /**
   * Expenses and payments in [from, to] by category, converted to the display currency, biggest first.
   * Transfers and income are not spending. Each (category, currency) is summed first and converted once;
   * currencies with no rate path are left out of the amounts and listed in `missing`.
   */
  spendingByCategory(from: string, to: string): Spending {
    if (!validDate(from) || !validDate(to) || to < from) throw new InvalidError("from/to must be YYYY-MM-DD with from <= to");
    const rows = this.db
      .prepare(
        `SELECT t.category_id, COALESCE(c.name, '') AS name, a.currency_code, SUM(t.amount_minor) AS minor
         FROM transactions t
         JOIN accounts a ON a.id = t.account_id
         LEFT JOIN categories c ON c.id = t.category_id
         WHERE t.occurred_on BETWEEN ? AND ? AND t.kind <> 'income' AND t.transfer_group IS NULL
         GROUP BY t.category_id, a.currency_code
         ORDER BY a.currency_code`,
      )
      .all(from, to) as unknown as Array<{ category_id: number | null; name: string; currency_code: string; minor: number }>;
    const conv = this.converter();
    const out: Spending = { from, to, currency: conv.target, total_minor: 0, categories: [], missing: [] };
    const byKey = new Map<number, CategorySpending>(); // 0 = no category
    const missing = new Set<string>();
    for (const r of rows) {
      const key = r.category_id ?? 0;
      let cat = byKey.get(key);
      if (!cat) {
        cat = { category_id: r.category_id, name: r.name, minor: 0, by_currency: [] };
        byKey.set(key, cat);
      }
      cat.by_currency.push({ currency_code: r.currency_code, minor: r.minor });
      const m = conv.toDisplay(r.minor, r.currency_code);
      if (m === null) {
        missing.add(r.currency_code);
        continue;
      }
      cat.minor += m.minor;
      out.total_minor += m.minor;
    }
    out.categories = [...byKey.values()].sort((a, b) => b.minor - a.minor || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    out.missing = [...missing].sort();
    return out;
  }

  // ---- period totals ----
  /**
   * Income and expenses in [from, to] converted to the display currency. Transfers are
   * left out. Each currency is summed first and converted once; currencies with no rate
   * path are left out and listed in `missing`.
   */
  periodTotals(from: string, to: string): PeriodTotals {
    const re = /^\d{4}-\d{2}-\d{2}$/;
    if (!re.test(from) || !re.test(to) || to < from) throw new InvalidError("from/to must be YYYY-MM-DD with from <= to");
    const flows = this.db
      .prepare(
        `SELECT a.currency_code,
                COALESCE(SUM(CASE WHEN t.kind = 'income' THEN t.amount_minor END), 0) AS income_minor,
                COALESCE(SUM(CASE WHEN t.kind <> 'income' THEN t.amount_minor END), 0) AS expense_minor
         FROM transactions t JOIN accounts a ON a.id = t.account_id
         WHERE t.occurred_on BETWEEN ? AND ? AND t.transfer_group IS NULL
         GROUP BY a.currency_code ORDER BY a.currency_code`,
      )
      .all(from, to) as unknown as CurrencyFlow[];
    const conv = this.converter();
    const out: PeriodTotals = {
      from, to, currency: conv.target, income_minor: 0, expense_minor: 0, net_minor: 0, by_currency: flows, missing: [],
    };
    for (const f of flows) {
      const inc = conv.toDisplay(f.income_minor, f.currency_code);
      const exp = conv.toDisplay(f.expense_minor, f.currency_code);
      if (inc === null || exp === null) {
        out.missing.push(f.currency_code);
        continue;
      }
      out.income_minor += inc.minor;
      out.expense_minor += exp.minor;
    }
    out.net_minor = out.income_minor - out.expense_minor;
    return out;
  }

  // ---- calendar ----
  /**
   * Done transactions in [from, to] plus scheduled occurrences due in that range
   * (recurring ones projected). Unpaid occurrences before today are "overdue".
   */
  calendar(from: string, to: string, now = new Date()): CalendarEvent[] {
    const re = /^\d{4}-\d{2}-\d{2}$/;
    if (!re.test(from) || !re.test(to) || to < from) throw new InvalidError("from/to must be YYYY-MM-DD with from <= to");
    const days = (Date.parse(to) - Date.parse(from)) / 86_400_000;
    if (days > MAX_CALENDAR_DAYS) throw new InvalidError(`range too large (max ${MAX_CALENDAR_DAYS} days)`);

    // A transfer appears once (its outgoing leg).
    const done = this.db
      .prepare(
        `SELECT t.occurred_on AS date,
                CASE WHEN t.transfer_group IS NOT NULL THEN 'transfer' ELSE t.kind END AS type,
                COALESCE(NULLIF(t.description, ''), t.kind) AS title,
                t.amount_minor, a.currency_code, a.id AS account_id, t.id AS transaction_id
         FROM transactions t JOIN accounts a ON a.id = t.account_id
         WHERE t.occurred_on BETWEEN ? AND ? AND (t.transfer_group IS NULL OR t.kind = 'expense')
         ORDER BY t.occurred_on, t.id`,
      )
      .all(from, to) as unknown as Omit<CalendarEvent, "status">[];
    const out: CalendarEvent[] = done.map((e) => ({ ...e, status: "done" as const }));

    const todayStr = now.toISOString().slice(0, 10);
    for (const p of this.listScheduledPayments()) {
      let due = p.next_due_on;
      let active = true;
      for (let i = 0; active && i < 400 && due <= to; i++) {
        if (due >= from) {
          out.push({
            date: due, type: "payment", status: due < todayStr ? "overdue" : "scheduled", title: p.name,
            amount_minor: p.amount_minor, currency_code: p.currency_code ?? "",
            account_id: p.account_id, scheduled_payment_id: p.id,
          });
        }
        [due, active] = nextDue(due, p.frequency);
      }
    }
    const conv = this.converter();
    for (const e of out) {
      const d = conv.display(e.amount_minor, e.currency_code);
      if (d) e.display = d;
    }
    return out;
  }

  // ---- categories ----
  listCategories(): Category[] {
    return this.db.prepare("SELECT id, name FROM categories ORDER BY name COLLATE NOCASE").all() as unknown as Category[];
  }

  createCategory(input: Partial<Category>): Category {
    const name = (input.name ?? "").trim();
    if (!name || name.length > 60) throw new InvalidError("name required (max 60 chars)");
    // The table's UNIQUE is case-sensitive; enforce case-insensitive uniqueness here.
    if (this.db.prepare("SELECT 1 FROM categories WHERE name = ? COLLATE NOCASE").get(name)) {
      throw new InvalidError(`category "${name}" already exists`);
    }
    const r = this.db.prepare("INSERT INTO categories (name) VALUES (?)").run(name);
    return { id: Number(r.lastInsertRowid), name };
  }

  updateCategory(id: number, input: Partial<Category>): Category {
    const name = (input.name ?? "").trim();
    if (!name || name.length > 60) throw new InvalidError("name required (max 60 chars)");
    if (this.db.prepare("SELECT 1 FROM categories WHERE name = ? COLLATE NOCASE AND id <> ?").get(name, id)) {
      throw new InvalidError(`category "${name}" already exists`);
    }
    const r = this.db.prepare("UPDATE categories SET name = ? WHERE id = ?").run(name, id);
    if (r.changes === 0) throw new NotFoundError("not found");
    return { id, name };
  }

  /** Refuses to delete a category that is still referenced. */
  deleteCategory(id: number): void {
    const row = this.db
      .prepare(
        `SELECT (SELECT COUNT(*) FROM transactions WHERE category_id = ?)
              + (SELECT COUNT(*) FROM budgets WHERE category_id = ?)
              + (SELECT COUNT(*) FROM scheduled_payments WHERE category_id = ?) AS used`,
      )
      .get(id, id, id) as { used: number };
    if (row.used > 0) throw new InvalidError(`category is in use (${row.used} references)`);
    const r = this.db.prepare("DELETE FROM categories WHERE id = ?").run(id);
    if (r.changes === 0) throw new NotFoundError("not found");
  }

  // ---- budgets ----
  /** Shared by create and update: normalizes and validates, throws InvalidError. */
  private validateBudget(input: Partial<Budget>) {
    const name = (input.name ?? "").trim();
    if (!name || !input.currency_code) throw new InvalidError("name and currency_code required");
    const limit = input.limit_minor ?? 0;
    if (limit < 0) throw new InvalidError("limit_minor must be >= 0");
    const { period_start: start, period_end: end } = input;
    const valid = (d?: string) => !!d && /^\d{4}-\d{2}-\d{2}$/.test(d) && !Number.isNaN(Date.parse(d));
    if (!valid(start) || !valid(end)) throw new InvalidError("period_start and period_end must be YYYY-MM-DD");
    if (end! < start!) throw new InvalidError("period_end must not be before period_start");
    return {
      name, limit, start: start!, end: end!, currency: input.currency_code,
      category_id: input.category_id ?? null,
    };
  }

  /** Currency can't change while transactions are linked (they must share it). */
  updateBudget(id: number, input: Partial<Budget>): Budget {
    const v = this.validateBudget(input);
    const cur = this.db.prepare("SELECT currency_code FROM budgets WHERE id = ?").get(id) as
      | { currency_code: string }
      | undefined;
    if (!cur) throw new NotFoundError("not found");
    if (cur.currency_code !== v.currency) {
      const { n } = this.db.prepare("SELECT COUNT(*) AS n FROM transactions WHERE budget_id = ?").get(id) as { n: number };
      if (n > 0) throw new InvalidError(`cannot change currency while ${n} transactions are linked`);
    }
    try {
      this.db
        .prepare(
          `UPDATE budgets SET name=?, category_id=?, currency_code=?, limit_minor=?, period_start=?, period_end=?
           WHERE id=?`,
        )
        .run(v.name, v.category_id, v.currency, v.limit, v.start, v.end, id);
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
    return {
      id, name: v.name, category_id: v.category_id, currency_code: v.currency,
      limit_minor: v.limit, period_start: v.start, period_end: v.end,
    };
  }

  createBudget(input: Partial<Budget>): Budget {
    const v = this.validateBudget(input);
    try {
      const r = this.db
        .prepare(
          `INSERT INTO budgets (name, category_id, currency_code, limit_minor, period_start, period_end)
           VALUES (?,?,?,?,?,?)`,
        )
        .run(v.name, v.category_id, v.currency, v.limit, v.start, v.end);
      return {
        id: Number(r.lastInsertRowid), name: v.name, category_id: v.category_id,
        currency_code: v.currency, limit_minor: v.limit, period_start: v.start, period_end: v.end,
      };
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
  }

  /** Unlinks its transactions (budget_id = NULL) and removes it, atomically. */
  deleteBudget(id: number): void {
    this.db.exec("BEGIN");
    try {
      this.db.prepare("UPDATE transactions SET budget_id = NULL WHERE budget_id = ?").run(id);
      const r = this.db.prepare("DELETE FROM budgets WHERE id = ?").run(id);
      if (r.changes === 0) throw new NotFoundError("not found");
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  budgetStatuses(): BudgetStatus[] {
    const rows = this.db
      .prepare(
        `SELECT b.id, b.name, b.category_id, c.name AS category_name, b.currency_code, b.limit_minor,
                b.period_start, b.period_end, COALESCE(SUM(t.amount_minor), 0) AS spent_minor
         FROM budgets b
         LEFT JOIN categories c ON c.id = b.category_id
         LEFT JOIN transactions t ON t.budget_id = b.id AND t.kind IN ('expense','payment')
              AND t.transfer_group IS NULL AND t.occurred_on BETWEEN b.period_start AND b.period_end
         GROUP BY b.id ORDER BY b.period_start DESC, b.id DESC`,
      )
      .all() as unknown as (Budget & { category_name: string | null; spent_minor: number })[];
    const conv = this.converter();
    return rows.map((b) => {
      const remaining = b.limit_minor - b.spent_minor;
      const status: BudgetStatus = { ...b, remaining_minor: remaining, over: remaining < 0 };
      const limit = conv.display(b.limit_minor, b.currency_code);
      const spent = conv.display(b.spent_minor, b.currency_code);
      if (limit && spent) {
        // remaining = limit - spent after converting, so the three figures add up
        status.display = {
          currency: limit.currency, limit_minor: limit.minor, spent_minor: spent.minor,
          remaining_minor: limit.minor - spent.minor, ...(limit.via ? { via: limit.via } : {}),
        };
      }
      return status;
    });
  }

  // ---- scheduled payments ----
  /** Shared by create and update: normalizes and validates, throws InvalidError. */
  private validateScheduled(input: Partial<ScheduledPayment>) {
    const name = (input.name ?? "").trim();
    const amount = input.amount_minor ?? 0;
    if (!name || !Number.isInteger(amount) || amount <= 0) throw new InvalidError("name and amount_minor (> 0) required");
    const frequency = input.frequency ?? "monthly";
    if (!["once", "weekly", "monthly", "yearly"].includes(frequency)) {
      throw new InvalidError("frequency must be once, weekly, monthly or yearly");
    }
    if (!validDate(input.next_due_on)) throw new InvalidError("next_due_on must be YYYY-MM-DD");
    const remind = input.remind_days_before || 3; // 0/omitted -> default, like the Go version
    if (remind < 0 || remind > 60) throw new InvalidError("remind_days_before must be between 1 and 60");
    return {
      account_id: input.account_id ?? 0,
      category_id: input.category_id ?? null,
      name,
      amount_minor: amount,
      frequency: frequency as Frequency,
      next_due_on: input.next_due_on!,
      remind_days_before: remind,
    };
  }

  /** Billing currency of a payment vs. its account: stored is null when it equals the account's (or is empty). */
  private chargeCurrencyFor(accountId: number, code: string | undefined): { stored: string | null; account: string } {
    const acc = this.db.prepare("SELECT currency_code AS cur FROM accounts WHERE id = ?").get(accountId) as
      | { cur: string }
      | undefined;
    if (!acc) throw new InvalidError("unknown account");
    const c = (code ?? "").trim().toUpperCase();
    if (c === "" || c === acc.cur) return { stored: null, account: acc.cur };
    if (!this.db.prepare("SELECT 1 FROM currencies WHERE code = ?").get(c)) throw new InvalidError(`unknown currency "${c}"`);
    return { stored: c, account: acc.cur };
  }

  updateScheduledPayment(id: number, input: Partial<ScheduledPayment>): ScheduledPayment {
    const p = this.validateScheduled(input);
    const cc = this.chargeCurrencyFor(p.account_id, input.currency_code);
    try {
      const r = this.db
        .prepare(
          `UPDATE scheduled_payments SET account_id=?, category_id=?, name=?, amount_minor=?,
                  frequency=?, next_due_on=?, remind_days_before=?, currency_code=? WHERE id=? AND active=1`,
        )
        .run(p.account_id, p.category_id, p.name, p.amount_minor, p.frequency, p.next_due_on, p.remind_days_before, cc.stored, id);
      if (r.changes === 0) throw new NotFoundError("not found");
    } catch (e) {
      if (e instanceof NotFoundError) throw e;
      throw new InvalidError((e as Error).message);
    }
    return { id, active: 1, ...p, currency_code: cc.stored ?? cc.account, account_currency: cc.account };
  }

  /** Hard delete when it has no payment history; otherwise deactivate so history keeps its reference. */
  deleteScheduledPayment(id: number): void {
    this.db.exec("BEGIN");
    try {
      const live = this.db.prepare("SELECT 1 FROM scheduled_payments WHERE id = ? AND active = 1").get(id);
      if (!live) throw new NotFoundError("not found");
      const { n } = this.db
        .prepare("SELECT COUNT(*) AS n FROM payment_applications WHERE scheduled_payment_id = ?")
        .get(id) as { n: number };
      if (n > 0) {
        this.db.prepare("UPDATE scheduled_payments SET active = 0 WHERE id = ?").run(id);
      } else {
        this.db.prepare("DELETE FROM reminders WHERE scheduled_payment_id = ?").run(id);
        this.db.prepare("DELETE FROM scheduled_payments WHERE id = ?").run(id);
      }
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  createScheduledPayment(input: Partial<ScheduledPayment>): ScheduledPayment {
    const p = this.validateScheduled(input);
    const cc = this.chargeCurrencyFor(p.account_id, input.currency_code);
    try {
      const r = this.db
        .prepare(
          `INSERT INTO scheduled_payments (account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before, currency_code)
           VALUES (?,?,?,?,?,?,?,?)`,
        )
        .run(p.account_id, p.category_id, p.name, p.amount_minor, p.frequency, p.next_due_on, p.remind_days_before, cc.stored);
      return { id: Number(r.lastInsertRowid), active: 1, ...p, currency_code: cc.stored ?? cc.account, account_currency: cc.account };
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
  }

  /** Active payments with their effective billing currency and the amount in the display currency. */
  listScheduledPayments(): ScheduledPayment[] {
    const rows = this.db
      .prepare(
        `SELECT p.id, p.account_id, p.category_id, p.name, p.amount_minor, p.frequency, p.next_due_on,
                p.remind_days_before, p.active, COALESCE(p.currency_code, a.currency_code) AS currency_code,
                a.currency_code AS account_currency
         FROM scheduled_payments p JOIN accounts a ON a.id = p.account_id
         WHERE p.active = 1 ORDER BY p.next_due_on, p.id`,
      )
      .all() as unknown as ScheduledPayment[];
    const conv = this.converter();
    for (const p of rows) {
      const d = conv.display(p.amount_minor, p.currency_code!);
      if (d) p.display = d;
    }
    return rows;
  }

  /** Turn the next occurrence into a real transaction and advance the schedule (atomic). */
  applyPayment(id: number, paidOn = today(), rate?: string, rateSource?: string): Transaction {
    const p = this.db.prepare("SELECT * FROM scheduled_payments WHERE id = ?").get(id) as
      | (Omit<ScheduledPayment, "currency_code"> & { currency_code: string | null })
      | undefined;
    if (!p) throw new NotFoundError("not found");
    if (!p.active) throw new InvalidError("payment inactive");

    this.db.exec("BEGIN");
    try {
      // Billed in another currency than the account's: the account is charged the converted
      // amount (typed/Banguat rate, else the latest stored one); the original amount is kept.
      const t = this.createTransaction({
        account_id: p.account_id,
        category_id: p.category_id,
        kind: "payment",
        amount_minor: p.amount_minor,
        description: p.name,
        occurred_on: paidOn,
        ...(p.currency_code
          ? { charged_currency: p.currency_code, charged_minor: p.amount_minor, rate, rate_source: rateSource as "manual" | "banguat" | "ecb" | undefined }
          : {}),
      });
      try {
        this.db
          .prepare("INSERT INTO payment_applications (scheduled_payment_id, transaction_id, due_on) VALUES (?,?,?)")
          .run(p.id, t.id, p.next_due_on);
      } catch {
        throw new InvalidError(`already applied for ${p.next_due_on}`);
      }
      const [next, active] = nextDue(p.next_due_on, p.frequency);
      this.db.prepare("UPDATE scheduled_payments SET next_due_on = ?, active = ? WHERE id = ?").run(next, active ? 1 : 0, p.id);
      this.db.exec("COMMIT");
      return t;
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw e;
    }
  }

  // ---- reminders ----
  generateReminders(now = new Date()): number {
    const r = this.db
      .prepare(
        `INSERT OR IGNORE INTO reminders (scheduled_payment_id, due_on, remind_on)
         SELECT id, next_due_on, date(next_due_on, '-' || remind_days_before || ' days')
         FROM scheduled_payments
         WHERE active = 1 AND date(next_due_on, '-' || remind_days_before || ' days') <= ?`,
      )
      .run(now.toISOString().slice(0, 10));
    return Number(r.changes);
  }

  pendingReminders(): Reminder[] {
    const rows = this.pendingReminderRows();
    const conv = this.converter();
    for (const r of rows) {
      const d = conv.display(r.amount_minor, r.currency_code);
      if (d) r.display = d;
    }
    return rows;
  }

  private pendingReminderRows(): Reminder[] {
    return this.db
      .prepare(
        `SELECT r.id, r.scheduled_payment_id, p.name, r.due_on, r.remind_on,
                p.amount_minor, COALESCE(p.currency_code, a.currency_code) AS currency_code
         FROM reminders r JOIN scheduled_payments p ON p.id = r.scheduled_payment_id
         JOIN accounts a ON a.id = p.account_id
         WHERE r.dismissed_at IS NULL AND p.active = 1 AND r.due_on = p.next_due_on
           AND NOT EXISTS (SELECT 1 FROM payment_applications a
                           WHERE a.scheduled_payment_id = r.scheduled_payment_id AND a.due_on = r.due_on)
         ORDER BY r.due_on`,
      )
      .all() as unknown as Reminder[];
  }
}

/** Next due date and whether the schedule stays active. Tuple return = Go's multiple returns. */
export function nextDue(current: string, frequency: Frequency): [string, boolean] {
  const d = new Date(`${current}T00:00:00Z`);
  switch (frequency) {
    case "weekly":
      d.setUTCDate(d.getUTCDate() + 7);
      return [d.toISOString().slice(0, 10), true];
    case "monthly":
      return [addMonthsClamped(d, 1), true];
    case "yearly":
      return [addMonthsClamped(d, 12), true];
    default:
      return [current, false]; // "once"
  }
}

// Jan 31 + 1 month must be Feb 28/29, not Mar 3.
function addMonthsClamped(d: Date, months: number): string {
  const day = d.getUTCDate();
  const lastDay = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + months + 1, 0)).getUTCDate();
  const r = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + months, Math.min(day, lastDay)));
  return r.toISOString().slice(0, 10);
}
