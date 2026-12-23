-- Double-entry ledger. One sign: an account's balance is the sum of its entries,
-- money leaving an account is negative, money arriving is positive.

CREATE TABLE currencies (
    code  text PRIMARY KEY CHECK (code ~ '^[A-Z]{3}$'),
    scale smallint NOT NULL CHECK (scale BETWEEN 0 AND 4) -- digits after the decimal point of the minor unit
);

INSERT INTO currencies (code, scale) VALUES ('MYR', 2), ('IDR', 0);

CREATE TABLE ledger_accounts (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code           text UNIQUE CHECK (code ~ '^[a-z_]+$'),   -- system accounts
    sender_id      bigint UNIQUE REFERENCES senders (id),     -- one MYR wallet per Pengirim
    currency       text NOT NULL REFERENCES currencies (code),
    allow_negative boolean NOT NULL DEFAULT false,
    balance        bigint NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_accounts_one_owner CHECK ((code IS NULL) <> (sender_id IS NULL)),
    -- Money rule 6: the database refuses a balance below zero, whatever the code does.
    CONSTRAINT ledger_accounts_balance_check CHECK (allow_negative OR balance >= 0),
    UNIQUE (id, currency)
);

CREATE TABLE ledger_transactions (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    idempotency_key text NOT NULL UNIQUE CHECK (char_length(idempotency_key) BETWEEN 1 AND 200),
    kind            text NOT NULL CHECK (kind ~ '^[a-z_]{1,40}$'),
    request_hash    bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    reverses_id     bigint UNIQUE REFERENCES ledger_transactions (id), -- a transaction is reversed at most once
    created_xact    xid8 NOT NULL DEFAULT pg_current_xact_id(),       -- entries may only join it inside this database transaction
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ledger_entries (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transaction_id bigint NOT NULL REFERENCES ledger_transactions (id),
    account_id     bigint NOT NULL,
    currency       text NOT NULL,
    amount         bigint NOT NULL CHECK (amount <> 0),
    FOREIGN KEY (account_id, currency) REFERENCES ledger_accounts (id, currency)
);

CREATE INDEX ledger_entries_transaction_id ON ledger_entries (transaction_id);
CREATE INDEX ledger_entries_account_id ON ledger_entries (account_id);

-- The balance column follows the entries, and nothing else may change it.
CREATE FUNCTION ledger_apply_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE ledger_accounts SET balance = balance + NEW.amount WHERE id = NEW.account_id;
    RETURN NULL;
END $$;

CREATE TRIGGER ledger_entries_apply AFTER INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_apply_entry();

-- A committed transaction is closed: a balanced pair added to it later would move money without a new key.
CREATE FUNCTION ledger_entry_joins_open_transaction() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (SELECT created_xact FROM ledger_transactions WHERE id = NEW.transaction_id) IS DISTINCT FROM pg_current_xact_id() THEN
        RAISE EXCEPTION 'ledger transaction % is closed', NEW.transaction_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER ledger_entries_open_transaction BEFORE INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_entry_joins_open_transaction();

-- An account starts at 0, and only its balance ever changes, only from ledger_apply_entry.
-- limit: pg_trigger_depth cannot tell ledger_apply_entry from another trigger, and the table owner can
-- disable triggers. Both close only with an API database role that is not the owner (backlog EZM-19).
CREATE FUNCTION ledger_guard_account() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.balance <> 0 THEN
            RAISE EXCEPTION 'a ledger account starts at 0' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.balance IS DISTINCT FROM OLD.balance AND pg_trigger_depth() < 2 THEN
        RAISE EXCEPTION 'ledger balance changes only through entries' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF (NEW.id, NEW.code, NEW.sender_id, NEW.currency, NEW.allow_negative, NEW.created_at)
       IS DISTINCT FROM (OLD.id, OLD.code, OLD.sender_id, OLD.currency, OLD.allow_negative, OLD.created_at) THEN
        RAISE EXCEPTION 'ledger account owner, currency and limit are fixed' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER ledger_accounts_guard BEFORE INSERT OR UPDATE ON ledger_accounts
    FOR EACH ROW EXECUTE FUNCTION ledger_guard_account();

-- Money rule 1: at commit, every transaction has at least two entries and sums to zero per currency.
CREATE FUNCTION ledger_check_balanced() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    tx bigint;
BEGIN
    -- IF, not CASE: PL/pgSQL only resolves the field of the branch it takes.
    IF TG_TABLE_NAME = 'ledger_entries' THEN
        tx := NEW.transaction_id;
    ELSE
        tx := NEW.id;
    END IF;
    IF (SELECT count(*) FROM ledger_entries WHERE transaction_id = tx) < 2 THEN
        RAISE EXCEPTION 'ledger transaction % has fewer than two entries', tx USING ERRCODE = 'check_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM ledger_entries WHERE transaction_id = tx GROUP BY currency HAVING sum(amount) <> 0) THEN
        RAISE EXCEPTION 'ledger transaction % does not sum to zero', tx USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER ledger_entries_balanced AFTER INSERT ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION ledger_check_balanced();
CREATE CONSTRAINT TRIGGER ledger_transactions_balanced AFTER INSERT ON ledger_transactions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION ledger_check_balanced();

-- Money rule 4: records are never edited. Corrections are reversing transactions.
CREATE FUNCTION ledger_refuse_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'ledger records are never changed; post a reversing transaction' USING ERRCODE = 'integrity_constraint_violation';
END $$;

CREATE TRIGGER ledger_entries_immutable BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_refuse_change();
CREATE TRIGGER ledger_entries_no_truncate BEFORE TRUNCATE ON ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION ledger_refuse_change();
CREATE TRIGGER ledger_transactions_immutable BEFORE UPDATE OR DELETE ON ledger_transactions
    FOR EACH ROW EXECUTE FUNCTION ledger_refuse_change();
CREATE TRIGGER ledger_transactions_no_truncate BEFORE TRUNCATE ON ledger_transactions
    FOR EACH STATEMENT EXECUTE FUNCTION ledger_refuse_change();

-- System accounts from plan.md 5.2. Only sources outside EZMonin may go negative.
INSERT INTO ledger_accounts (code, currency, allow_negative) VALUES
    ('cash_stripe_myr', 'MYR', true),   -- money that came in through Stripe
    ('send_hold_myr',   'MYR', false),  -- held for transfers until payout succeeds or fails
    ('fx_position_myr', 'MYR', true),   -- MYR handed over for Rupiah
    ('fee_income_myr',  'MYR', false),  -- transfer fees
    ('partner_myr',     'MYR', false),  -- MYR paid to the FX partner
    ('fx_position_idr', 'IDR', false),  -- Rupiah stock; a payout without stock is refused
    ('partner_idr',     'IDR', true),   -- Rupiah bought from the FX partner
    ('cash_xendit_idr', 'IDR', false);  -- Rupiah paid out through Xendit

-- Pengirim who signed up before the ledger existed get their wallet now.
INSERT INTO ledger_accounts (sender_id, currency) SELECT id, 'MYR' FROM senders ORDER BY id;
