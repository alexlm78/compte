-- Charge currency: the currency a payment is billed in when it differs from the
-- account it is paid from. The account balance always moves in the account's own
-- currency, so amounts are converted when the payment is registered/applied.
--
-- scheduled_payments.currency_code: NULL = the account's currency; amount_minor is
-- expressed in this currency.
ALTER TABLE scheduled_payments ADD COLUMN currency_code TEXT REFERENCES currencies(code);

-- transactions.charged_*: the original billed amount, kept for reference. amount_minor
-- is always in the account's currency. Both NULL when no conversion happened.
ALTER TABLE transactions ADD COLUMN charged_currency TEXT REFERENCES currencies(code);
ALTER TABLE transactions ADD COLUMN charged_minor INTEGER CHECK (charged_minor IS NULL OR charged_minor > 0);
