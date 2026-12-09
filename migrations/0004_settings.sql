-- App-wide properties (key/value). display_currency: the currency the dashboard
-- totals are converted to. Deleting that currency is refused by the app.
CREATE TABLE app_settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

INSERT INTO app_settings (key, value) VALUES ('display_currency', 'USD');
