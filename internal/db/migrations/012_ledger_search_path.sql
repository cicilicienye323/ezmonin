-- The ledger trigger functions name their tables without a schema. A temp table is searched first
-- unless pg_temp is listed, so the API role could create a temp ledger_entries holding a balanced
-- pair and commit a single unbalanced line in the real table (EZM-19 audit). Every ledger function
-- now looks in this schema only, and the API role cannot create temp tables at all.
DO $$
DECLARE
    f text;
BEGIN
    FOREACH f IN ARRAY ARRAY['ledger_apply_entry', 'ledger_entry_joins_open_transaction',
                             'ledger_guard_account', 'ledger_check_balanced', 'ledger_refuse_change'] LOOP
        EXECUTE format('ALTER FUNCTION %I() SET search_path = %I, pg_temp', f, current_schema());
    END LOOP;
    -- TEMP is granted to PUBLIC by default; the owner keeps it as a superuser.
    EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
END $$;
