-- Daily automatic exchange rate refresh, opt-in per source. The app also stores
-- last_auto_rates_<source> (the day it last succeeded) in this table on demand.
INSERT INTO app_settings (key, value) VALUES
    ('auto_rates_banguat', '0'),
    ('auto_rates_ecb', '0');
