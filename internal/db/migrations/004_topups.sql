-- A top-up is an intention to add money. It reaches the ledger only when Stripe reports it paid.
CREATE TABLE topups (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id             bigint NOT NULL REFERENCES senders (id),
    amount                bigint NOT NULL CHECK (amount BETWEEN 1000 AND 500000), -- sen: RM10.00 to RM5,000.00
    request_key           text NOT NULL CHECK (request_key ~ '^[A-Za-z0-9-]{8,100}$'),
    stripe_session_id     text UNIQUE,
    checkout_url          text,
    status                text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'paid', 'failed', 'expired')),
    ledger_transaction_id bigint UNIQUE REFERENCES ledger_transactions (id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (sender_id, request_key),
    -- Paid means credited, and only paid is credited.
    CONSTRAINT topups_paid_has_ledger CHECK ((status = 'paid') = (ledger_transaction_id IS NOT NULL))
);

CREATE INDEX topups_sender_id ON topups (sender_id);
