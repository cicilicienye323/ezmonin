-- When a transfer reached Xendit, and when it ended (paid or failed).
ALTER TABLE transfers
    ADD COLUMN sent_at    timestamptz,
    ADD COLUMN settled_at timestamptz;

-- Transfers from before this step get their last change as the time; only local data has them.
UPDATE transfers SET sent_at = updated_at WHERE xendit_payout_id IS NOT NULL;
UPDATE transfers SET settled_at = updated_at WHERE status IN ('paid', 'failed');

ALTER TABLE transfers
    ADD CONSTRAINT transfers_sent_at CHECK (xendit_payout_id IS NULL OR sent_at IS NOT NULL),
    ADD CONSTRAINT transfers_settled_at CHECK ((status IN ('paid', 'failed')) = (settled_at IS NOT NULL));

-- The simulated SMS or e-wallet message to the recipient, written once when a payout succeeds.
-- No real message is sent.
CREATE TABLE recipient_notices (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transfer_id bigint NOT NULL UNIQUE REFERENCES transfers (id),
    channel     text NOT NULL CHECK (channel IN ('ID_BRI', 'ID_DANA', 'ID_GOPAY')),
    body        text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 160),
    created_at  timestamptz NOT NULL DEFAULT now()
);
