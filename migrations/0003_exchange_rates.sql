-- Exchange rates. rate_e8 = units of to_code per 1 from_code, scaled by 1e8
-- (integer math only, same rule as money). Rows are history: the newest
-- (rate_date, id) per pair is the current one; the inverse pair is derived.
CREATE TABLE exchange_rates (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    from_code  TEXT NOT NULL REFERENCES currencies(code),
    to_code    TEXT NOT NULL REFERENCES currencies(code),
    rate_e8    INTEGER NOT NULL CHECK (rate_e8 > 0),
    source     TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','banguat')),
    rate_date  TEXT NOT NULL,                      -- YYYY-MM-DD the rate applies to
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    CHECK (from_code <> to_code)
);

CREATE INDEX idx_exchange_rates_pair ON exchange_rates (from_code, to_code, rate_date DESC, id DESC);
