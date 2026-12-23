-- A quote is the price a Pengirim saw: rate, fee and Rupiah, locked for 30 seconds. Never updated.
-- Amounts in sen, rates at scale 4 (35000000 = Rp3.500 per RM), Rupiah whole.
CREATE TABLE quotes (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id    bigint NOT NULL REFERENCES senders (id),
    amount       bigint NOT NULL CHECK (amount BETWEEN 1000 AND 500000),
    fee          bigint NOT NULL CHECK (fee >= 0),
    total        bigint NOT NULL,
    partner_rate bigint NOT NULL CHECK (partner_rate > 0),
    rate         bigint NOT NULL CHECK (rate > 0 AND rate <= partner_rate),
    idr_amount   bigint NOT NULL CHECK (idr_amount > 0),
    rate_at      timestamptz NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    CHECK (total = amount + fee),
    CHECK (expires_at > created_at)
);

CREATE INDEX quotes_sender_created ON quotes (sender_id, created_at);

-- A transfer is a quote the Pengirim sent to one of her recipients. Its total is held in
-- send_hold_myr until the payout (EZM-9) succeeds or fails.
CREATE TABLE transfers (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id             bigint NOT NULL REFERENCES senders (id),
    request_key           text NOT NULL CHECK (request_key ~ '^[A-Za-z0-9-]{8,100}$'),
    quote_id              bigint NOT NULL UNIQUE REFERENCES quotes (id),
    recipient_id          bigint NOT NULL REFERENCES recipients (id),
    status                text NOT NULL DEFAULT 'held' CHECK (status IN ('held')),
    ledger_transaction_id bigint UNIQUE REFERENCES ledger_transactions (id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (sender_id, request_key)
);

CREATE INDEX transfers_sender_id ON transfers (sender_id);
