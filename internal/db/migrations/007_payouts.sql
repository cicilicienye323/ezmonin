-- A transfer goes held -> sending -> sent -> paid or failed. sending: the Rupiah is reserved and
-- Xendit is being asked; sent: Xendit accepted the payout.
ALTER TABLE transfers DROP CONSTRAINT transfers_status_check;
ALTER TABLE transfers ADD CONSTRAINT transfers_status_check CHECK (status IN ('held', 'sending', 'sent', 'paid', 'failed'));

ALTER TABLE transfers
    ADD COLUMN xendit_payout_id       text UNIQUE,
    ADD COLUMN failure_code           text CHECK (failure_code ~ '^[A-Z_]{1,60}$'),
    ADD COLUMN reserve_transaction_id bigint UNIQUE REFERENCES ledger_transactions (id),
    ADD COLUMN payout_transaction_id  bigint UNIQUE REFERENCES ledger_transactions (id),
    ADD COLUMN refund_transaction_id  bigint UNIQUE REFERENCES ledger_transactions (id),
    ADD COLUMN updated_at             timestamptz NOT NULL DEFAULT now();

-- Each state carries the records that prove it.
ALTER TABLE transfers
    ADD CONSTRAINT transfers_sending_reserved CHECK (status NOT IN ('sending', 'sent', 'paid') OR reserve_transaction_id IS NOT NULL),
    ADD CONSTRAINT transfers_sent_has_payout CHECK (status NOT IN ('sent', 'paid') OR xendit_payout_id IS NOT NULL),
    ADD CONSTRAINT transfers_paid_settled CHECK ((status = 'paid') = (payout_transaction_id IS NOT NULL)),
    ADD CONSTRAINT transfers_failed_refunded CHECK ((status = 'failed') = (refund_transaction_id IS NOT NULL AND failure_code IS NOT NULL));

CREATE INDEX transfers_open ON transfers (status, id) WHERE status IN ('held', 'sending', 'sent');
