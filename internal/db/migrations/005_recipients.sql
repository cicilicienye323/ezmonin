-- A recipient is where a Pengirim sends Rupiah. holder_name comes from the bank check, never from the browser.
CREATE TABLE recipients (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id      bigint NOT NULL REFERENCES senders (id),
    label          text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 30),
    channel        text NOT NULL CHECK (channel IN ('ID_BRI', 'ID_DANA', 'ID_GOPAY')), -- Xendit channel codes
    account_number text NOT NULL CHECK (account_number ~ '^[0-9]{10,17}$'),
    holder_name    text NOT NULL CHECK (char_length(holder_name) BETWEEN 1 AND 100),
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (sender_id, channel, account_number)
);

-- One row per bank name check, so a Pengirim can be held to a number of checks per hour.
CREATE TABLE recipient_checks (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id  bigint NOT NULL REFERENCES senders (id),
    checked_at timestamptz NOT NULL
);
CREATE INDEX recipient_checks_sender_time ON recipient_checks (sender_id, checked_at);
