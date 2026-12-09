-- Transfers are two linked transactions (an 'expense' leg on the source account and
-- an 'income' leg on the destination) sharing transfer_group. Balances stay correct
-- with no change to the balance query; budgets ignore rows with a transfer_group.
ALTER TABLE transactions ADD COLUMN transfer_group TEXT;
CREATE INDEX idx_tx_transfer ON transactions(transfer_group);
CREATE INDEX idx_tx_date ON transactions(occurred_on);

-- Calendar/list color per movement type (user-configurable).
CREATE TABLE kind_colors (
    kind  TEXT PRIMARY KEY CHECK (kind IN ('payment','expense','income','transfer')),
    color TEXT NOT NULL CHECK (color GLOB '#[0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f][0-9A-Fa-f]')
);

INSERT INTO kind_colors (kind, color) VALUES
    ('payment',  '#3B82F6'),
    ('expense',  '#EF4444'),
    ('income',   '#10B981'),
    ('transfer', '#F59E0B');
