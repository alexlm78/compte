// Data access layer: the TypeScript twin of internal/store in the Go version.
import { randomBytes } from "node:crypto";
import type { DB } from "./db.js";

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
}

export type DisplayType = TxKind | "transfer";

export interface Transfer {
  from_account_id: number;
  to_account_id: number;
  amount_minor: number;
  description?: string;
  occurred_on?: string;
  transfer_group?: string;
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
}

export interface Reminder {
  id: number;
  scheduled_payment_id: number;
  name: string;
  due_on: string;
  remind_on: string;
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
  listCurrencies(): { code: string; name: string; minor_unit: number }[] {
    return this.db
      .prepare("SELECT code, name, minor_unit FROM currencies ORDER BY code")
      .all() as unknown as { code: string; name: string; minor_unit: number }[];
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
      };
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
  }

  listAccounts(): Account[] {
    return this.db
      .prepare(
        `SELECT a.id, a.name, a.kind, a.currency_code, a.opening_minor,
                a.opening_minor + COALESCE(SUM(CASE t.kind WHEN 'income' THEN t.amount_minor
                                                           ELSE -t.amount_minor END), 0) AS balance_minor
         FROM accounts a LEFT JOIN transactions t ON t.account_id = a.id
         WHERE a.archived = 0 GROUP BY a.id ORDER BY a.name`,
      )
      .all() as unknown as Account[];
  }

  // ---- transactions ----
  createTransaction(input: Partial<Transaction>): Transaction {
    if (!input.amount_minor || input.amount_minor <= 0) throw new InvalidError("amount_minor must be > 0");
    // A transaction linked to a budget must use the same currency as that budget.
    if (input.budget_id != null) {
      const row = this.db
        .prepare(
          `SELECT a.currency_code AS acc, b.currency_code AS bud
           FROM accounts a, budgets b WHERE a.id = ? AND b.id = ?`,
        )
        .get(input.account_id ?? 0, input.budget_id) as { acc: string; bud: string } | undefined;
      if (!row) throw new InvalidError("unknown account or budget");
      if (row.acc !== row.bud) {
        throw new InvalidError(`account currency ${row.acc} differs from budget currency ${row.bud}`);
      }
    }
    const t = {
      account_id: input.account_id ?? 0,
      category_id: input.category_id ?? null,
      budget_id: input.budget_id ?? null,
      kind: input.kind ?? "expense",
      amount_minor: input.amount_minor,
      description: input.description ?? "",
      occurred_on: input.occurred_on ?? today(),
    };
    try {
      const r = this.db
        .prepare(
          `INSERT INTO transactions (account_id, category_id, budget_id, kind, amount_minor, description, occurred_on)
           VALUES (?,?,?,?,?,?,?)`,
        )
        .run(t.account_id, t.category_id, t.budget_id, t.kind, t.amount_minor, t.description, t.occurred_on);
      return { id: Number(r.lastInsertRowid), ...t, type: t.kind };
    } catch (e) {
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
                transfer_group, CASE WHEN transfer_group IS NOT NULL THEN 'transfer' ELSE kind END AS type
         FROM transactions
         WHERE (? = 0 OR account_id = ?) AND (? = '' OR occurred_on >= ?) AND (? = '' OR occurred_on <= ?)
         ORDER BY occurred_on DESC, id DESC LIMIT ?`,
      )
      .all(accountId, accountId, from, from, to, to, lim) as unknown as Transaction[];
  }

  // ---- transfers ----
  /** Two linked transactions (expense out, income in), same currency, atomic. */
  createTransfer(input: Partial<Transfer>): Transfer {
    const from = input.from_account_id ?? 0;
    const to = input.to_account_id ?? 0;
    const amount = input.amount_minor ?? 0;
    if (from === to) throw new InvalidError("source and destination accounts must differ");
    if (!Number.isInteger(amount) || amount <= 0) throw new InvalidError("amount_minor must be > 0");
    const row = this.db
      .prepare(
        `SELECT f.currency_code AS fc, d.currency_code AS dc FROM accounts f, accounts d
         WHERE f.id = ? AND d.id = ? AND f.archived = 0 AND d.archived = 0`,
      )
      .get(from, to) as { fc: string; dc: string } | undefined;
    if (!row) throw new InvalidError("unknown account");
    if (row.fc !== row.dc) {
      throw new InvalidError(`transfers between different currencies (${row.fc} → ${row.dc}) are not supported`);
    }
    const group = randomBytes(8).toString("hex");
    const date = input.occurred_on || today();
    const desc = input.description || "Transferencia";
    const insert = this.db.prepare(
      `INSERT INTO transactions (account_id, kind, amount_minor, description, occurred_on, transfer_group)
       VALUES (?,?,?,?,?,?)`,
    );
    this.db.exec("BEGIN");
    try {
      insert.run(from, "expense", amount, desc, date, group);
      insert.run(to, "income", amount, desc, date, group);
      this.db.exec("COMMIT");
    } catch (e) {
      this.db.exec("ROLLBACK");
      throw new InvalidError((e as Error).message);
    }
    return { from_account_id: from, to_account_id: to, amount_minor: amount, description: desc, occurred_on: date, transfer_group: group };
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

    const currency = new Map(this.listAccounts().map((a) => [a.id, a.currency_code]));
    const todayStr = now.toISOString().slice(0, 10);
    for (const p of this.listScheduledPayments()) {
      let due = p.next_due_on;
      let active = true;
      for (let i = 0; active && i < 400 && due <= to; i++) {
        if (due >= from) {
          out.push({
            date: due, type: "payment", status: due < todayStr ? "overdue" : "scheduled", title: p.name,
            amount_minor: p.amount_minor, currency_code: currency.get(p.account_id) ?? "",
            account_id: p.account_id, scheduled_payment_id: p.id,
          });
        }
        [due, active] = nextDue(due, p.frequency);
      }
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
    return rows.map((b) => {
      const remaining = b.limit_minor - b.spent_minor;
      return { ...b, remaining_minor: remaining, over: remaining < 0 };
    });
  }

  // ---- scheduled payments ----
  createScheduledPayment(input: Partial<ScheduledPayment>): ScheduledPayment {
    if (!input.name || !input.amount_minor || input.amount_minor <= 0 || !input.next_due_on) {
      throw new InvalidError("name, amount_minor, next_due_on required");
    }
    const p = {
      account_id: input.account_id ?? 0,
      category_id: input.category_id ?? null,
      name: input.name,
      amount_minor: input.amount_minor,
      frequency: input.frequency ?? "monthly",
      next_due_on: input.next_due_on,
      remind_days_before: input.remind_days_before || 3,
    };
    try {
      const r = this.db
        .prepare(
          `INSERT INTO scheduled_payments (account_id, category_id, name, amount_minor, frequency, next_due_on, remind_days_before)
           VALUES (?,?,?,?,?,?,?)`,
        )
        .run(p.account_id, p.category_id, p.name, p.amount_minor, p.frequency, p.next_due_on, p.remind_days_before);
      return { id: Number(r.lastInsertRowid), active: 1, ...p };
    } catch (e) {
      throw new InvalidError((e as Error).message);
    }
  }

  listScheduledPayments(): ScheduledPayment[] {
    return this.db
      .prepare("SELECT * FROM scheduled_payments WHERE active = 1 ORDER BY next_due_on")
      .all() as unknown as ScheduledPayment[];
  }

  /** Turn the next occurrence into a real transaction and advance the schedule (atomic). */
  applyPayment(id: number, paidOn = today()): Transaction {
    const p = this.db.prepare("SELECT * FROM scheduled_payments WHERE id = ?").get(id) as
      | ScheduledPayment
      | undefined;
    if (!p) throw new NotFoundError("not found");
    if (!p.active) throw new InvalidError("payment inactive");

    this.db.exec("BEGIN");
    try {
      const t = this.createTransaction({
        account_id: p.account_id,
        category_id: p.category_id,
        kind: "payment",
        amount_minor: p.amount_minor,
        description: p.name,
        occurred_on: paidOn,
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
    return this.db
      .prepare(
        `SELECT r.id, r.scheduled_payment_id, p.name, r.due_on, r.remind_on
         FROM reminders r JOIN scheduled_payments p ON p.id = r.scheduled_payment_id
         WHERE r.dismissed_at IS NULL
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
