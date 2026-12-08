-- Money is stored as INTEGER minor units (cents). Never use REAL for money.

CREATE TABLE currencies (
    code       TEXT PRIMARY KEY,          -- ISO 4217: USD, EUR, MXN
    name       TEXT NOT NULL,
    minor_unit INTEGER NOT NULL DEFAULT 2 -- decimal places
);

INSERT INTO currencies (code, name, minor_unit) VALUES
    ('USD', 'US Dollar', 2),
    ('EUR', 'Euro', 2),
    ('MXN', 'Mexican Peso', 2),
    ('DOP', 'Dominican Peso', 2),
    ('GTQ', 'Guatemalan Quetzal', 2);

CREATE TABLE accounts (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT NOT NULL,
    kind          TEXT NOT NULL DEFAULT 'checking'
                  CHECK (kind IN ('checking','savings','cash','credit','other')),
    currency_code TEXT NOT NULL REFERENCES currencies(code),
    opening_minor INTEGER NOT NULL DEFAULT 0,
    archived      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE categories (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE
);

CREATE TABLE budgets (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT NOT NULL,
    category_id   INTEGER REFERENCES categories(id),
    currency_code TEXT NOT NULL REFERENCES currencies(code),
    limit_minor   INTEGER NOT NULL CHECK (limit_minor >= 0),
    period_start  TEXT NOT NULL, -- YYYY-MM-DD
    period_end    TEXT NOT NULL,
    CHECK (period_end >= period_start)
);

CREATE TABLE scheduled_payments (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id         INTEGER NOT NULL REFERENCES accounts(id),
    category_id        INTEGER REFERENCES categories(id),
    name               TEXT NOT NULL,
    amount_minor       INTEGER NOT NULL CHECK (amount_minor > 0),
    frequency          TEXT NOT NULL CHECK (frequency IN ('once','weekly','monthly','yearly')),
    next_due_on        TEXT NOT NULL, -- YYYY-MM-DD
    remind_days_before INTEGER NOT NULL DEFAULT 3,
    active             INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE transactions (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id   INTEGER NOT NULL REFERENCES accounts(id),
    category_id  INTEGER REFERENCES categories(id),
    budget_id    INTEGER REFERENCES budgets(id),
    kind         TEXT NOT NULL CHECK (kind IN ('expense','income','payment')),
    amount_minor INTEGER NOT NULL CHECK (amount_minor > 0), -- sign comes from kind
    description  TEXT NOT NULL DEFAULT '',
    occurred_on  TEXT NOT NULL,  -- YYYY-MM-DD
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_tx_account_date ON transactions(account_id, occurred_on);
CREATE INDEX idx_tx_budget ON transactions(budget_id);

-- A scheduled payment occurrence that was paid (applied) by a transaction.
CREATE TABLE payment_applications (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    scheduled_payment_id INTEGER NOT NULL REFERENCES scheduled_payments(id),
    transaction_id       INTEGER NOT NULL REFERENCES transactions(id),
    due_on               TEXT NOT NULL,
    applied_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (scheduled_payment_id, due_on)
);

CREATE TABLE reminders (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    scheduled_payment_id INTEGER NOT NULL REFERENCES scheduled_payments(id),
    due_on               TEXT NOT NULL,
    remind_on            TEXT NOT NULL,
    dismissed_at         TEXT,
    UNIQUE (scheduled_payment_id, due_on)
);

-- ---------- authentication ----------

CREATE TABLE users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT NOT NULL,          -- bcrypt, never plaintext
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

-- Only the SHA-256 of the session token is stored; the raw token lives in the cookie.
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,             -- RFC3339 UTC
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_sessions_user ON sessions(user_id);

-- Initial user (bcrypt cost 12). Change the password after first login.
INSERT INTO users (email, password_hash) VALUES
    ('alejandro@kreaker.dev', '$2b$12$dyJ0znnEiCBqq2t8EWQDDeV4EP17ri7zNIDOzS7sC7zPFWagGvEXa');
