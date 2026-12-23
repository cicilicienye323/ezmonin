-- A payout Xendit reverses after it succeeded: the transfer was paid, then reversed (EZM-20).
-- The money goes back in full, so a reversed transfer keeps its payout and also has a refund.
ALTER TABLE transfers DROP CONSTRAINT transfers_status_check;
ALTER TABLE transfers ADD CONSTRAINT transfers_status_check
    CHECK (status IN ('held', 'sending', 'sent', 'paid', 'failed', 'reversed'));

ALTER TABLE transfers
    ADD COLUMN reversed_at             timestamptz,
    ADD COLUMN reversal_transaction_id bigint UNIQUE REFERENCES ledger_transactions (id); -- the payout put back

ALTER TABLE transfers
    DROP CONSTRAINT transfers_sending_reserved,
    DROP CONSTRAINT transfers_sent_has_payout,
    DROP CONSTRAINT transfers_paid_settled,
    DROP CONSTRAINT transfers_failed_refunded,
    DROP CONSTRAINT transfers_settled_at;

ALTER TABLE transfers
    ADD CONSTRAINT transfers_sending_reserved
        CHECK (status NOT IN ('sending', 'sent', 'paid', 'reversed') OR reserve_transaction_id IS NOT NULL),
    ADD CONSTRAINT transfers_sent_has_payout
        CHECK (status NOT IN ('sent', 'paid', 'reversed') OR xendit_payout_id IS NOT NULL),
    ADD CONSTRAINT transfers_paid_settled
        CHECK ((status IN ('paid', 'reversed')) = (payout_transaction_id IS NOT NULL)),
    ADD CONSTRAINT transfers_failed_refunded
        CHECK ((status IN ('failed', 'reversed')) = (refund_transaction_id IS NOT NULL AND failure_code IS NOT NULL)),
    ADD CONSTRAINT transfers_settled_at
        CHECK ((status IN ('paid', 'failed', 'reversed')) = (settled_at IS NOT NULL)),
    ADD CONSTRAINT transfers_reversed
        CHECK ((status = 'reversed') = (reversal_transaction_id IS NOT NULL AND reversed_at IS NOT NULL));
