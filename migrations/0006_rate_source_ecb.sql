-- Allow rates fetched from the European Central Bank (source 'ecb').
-- SQLite can't change a CHECK in place, so the table is rebuilt.
CREATE TABLE exchange_rates_new (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    from_code  TEXT NOT NULL REFERENCES currencies(code),
    to_code    TEXT NOT NULL REFERENCES currencies(code),
    rate_e8    INTEGER NOT NULL CHECK (rate_e8 > 0),
    source     TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','banguat','ecb')),
    rate_date  TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    CHECK (from_code <> to_code)
);

INSERT INTO exchange_rates_new (id, from_code, to_code, rate_e8, source, rate_date, created_at)
    SELECT id, from_code, to_code, rate_e8, source, rate_date, created_at FROM exchange_rates;

DROP TABLE exchange_rates;
ALTER TABLE exchange_rates_new RENAME TO exchange_rates;

CREATE INDEX idx_exchange_rates_pair ON exchange_rates (from_code, to_code, rate_date DESC, id DESC);
