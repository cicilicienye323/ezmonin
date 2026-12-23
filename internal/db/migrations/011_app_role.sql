-- The API serves requests as ezmonin_app, which owns nothing: it cannot disable triggers, change
-- session_replication_role, or create objects, and it holds only the privileges below.
-- The owner role is used only to migrate. The API sets the role's password at start (internal/db AppConfig).

DO $$
BEGIN
    CREATE ROLE ezmonin_app LOGIN;
EXCEPTION WHEN duplicate_object OR unique_violation THEN
    NULL; -- roles belong to the whole cluster; another schema or a parallel test made it first
END $$;

DO $$
BEGIN
    EXECUTE format('GRANT USAGE ON SCHEMA %I TO ezmonin_app', current_schema());
END $$;

GRANT SELECT, INSERT, UPDATE, DELETE ON senders, sessions, operators, operator_sessions, topups,
    recipients, recipient_checks, quotes, transfers, rate_hours TO ezmonin_app;
-- Records are only added. The ledger triggers refuse changes too.
GRANT SELECT, INSERT ON ledger_transactions, ledger_entries, stock_buys, recipient_notices TO ezmonin_app;
-- UPDATE on one column only, so SELECT ... FOR UPDATE can lock a row; ledger_guard_account refuses
-- any change to created_at. The balance is written only by ledger_apply_entry below.
GRANT SELECT, INSERT, UPDATE (created_at) ON ledger_accounts TO ezmonin_app;
GRANT SELECT ON currencies TO ezmonin_app;

-- The balance follows the entries as the owner, with a fixed search_path so no object of the
-- caller's can stand in for ledger_accounts. This closes the limit noted in 003_ledger.
ALTER FUNCTION ledger_apply_entry() SECURITY DEFINER;
DO $$
BEGIN
    EXECUTE format('ALTER FUNCTION ledger_apply_entry() SET search_path = %I, pg_temp', current_schema());
END $$;
