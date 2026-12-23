CREATE TABLE senders (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name            text NOT NULL CHECK (char_length(name) BETWEEN 2 AND 60),
    phone           text NOT NULL UNIQUE CHECK (phone ~ '^\+601[0-9]{8,9}$'),
    pin_hash        text NOT NULL,
    failed_attempts integer NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    lock_level      integer NOT NULL DEFAULT 0 CHECK (lock_level >= 0),
    locked_until    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    sender_id  bigint NOT NULL REFERENCES senders (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX sessions_sender_id ON sessions (sender_id);
