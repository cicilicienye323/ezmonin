-- Rupiah bought from the FX partner by the stock worker: lines 6 and 7 of the money model.
-- The ledger transaction moves the money; this row keeps the partner rate it was bought at.
CREATE TABLE stock_buys (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ledger_transaction_id bigint NOT NULL UNIQUE REFERENCES ledger_transactions (id),
    partner_rate          bigint NOT NULL CHECK (partner_rate > 0),
    idr                   bigint NOT NULL CHECK (idr > 0),
    sen                   bigint NOT NULL CHECK (sen > 0),
    created_at            timestamptz NOT NULL DEFAULT now()
);
