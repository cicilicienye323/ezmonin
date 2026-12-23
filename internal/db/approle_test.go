package db_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	migrations "ezmonin/internal/db"
	"ezmonin/internal/dbtest"
)

// AC-1
func TestAPIServesAsRoleWithoutOwnership(t *testing.T) {
	owner := dbtest.New(t)
	app := dbtest.App(t, owner)
	ctx := context.Background()
	var user string
	var super bool
	if err := app.QueryRow(ctx, "SELECT current_user, rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&user, &super); err != nil {
		t.Fatal(err)
	}
	if user != migrations.AppRole || super {
		t.Fatalf("serving as %s (superuser %v), want %s without superuser", user, super, migrations.AppRole)
	}
	var owned int
	if err := app.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = current_schema() AND tableowner = current_user").Scan(&owned); err != nil {
		t.Fatal(err)
	}
	if owned != 0 {
		t.Fatalf("API role owns %d tables", owned)
	}
}

// AC-4: every table has an explicit row here; a new table without one fails.
func TestAPIRolePrivilegesPerTable(t *testing.T) {
	full := "DELETE,INSERT,SELECT,UPDATE"
	want := map[string]string{
		"senders": full, "sessions": full, "operators": full, "operator_sessions": full, "topups": full,
		"recipients": full, "recipient_checks": full, "quotes": full, "transfers": full, "rate_hours": full,
		"ledger_accounts":     "INSERT,SELECT,UPDATE(created_at)",
		"ledger_transactions": "INSERT,SELECT", "ledger_entries": "INSERT,SELECT",
		"stock_buys": "INSERT,SELECT", "recipient_notices": "INSERT,SELECT",
		"currencies":        "SELECT",
		"schema_migrations": "",
	}
	owner := dbtest.New(t)
	ctx := context.Background()
	rows, err := owner.Query(ctx, `
		SELECT c.relname,
		       coalesce((SELECT string_agg(p, ',' ORDER BY p) FROM unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE','TRUNCATE','REFERENCES','TRIGGER']) p
		                 WHERE has_table_privilege($1, c.oid, p)), ''),
		       coalesce((SELECT string_agg(a.attname, ',' ORDER BY a.attname) FROM pg_attribute a
		                 WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		                   AND NOT has_table_privilege($1, c.oid, 'UPDATE')
		                   AND has_column_privilege($1, c.oid, a.attname, 'UPDATE')), '')
		FROM pg_class c WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind = 'r'`, migrations.AppRole)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var table, privs, cols string
		if err := rows.Scan(&table, &privs, &cols); err != nil {
			t.Fatal(err)
		}
		list := []string{}
		if privs != "" {
			list = strings.Split(privs, ",")
		}
		if cols != "" {
			list = append(list, "UPDATE("+cols+")")
		}
		slices.Sort(list)
		got[table] = strings.Join(list, ",")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for table, privs := range got {
		w, ok := want[table]
		if !ok {
			t.Errorf("table %s has no row in this test; decide its API role privileges", table)
		} else if privs != w {
			t.Errorf("%s: API role has %q, want %q", table, privs, w)
		}
	}
	for table := range want {
		if _, ok := got[table]; !ok {
			t.Errorf("table %s is listed here but does not exist", table)
		}
	}
	var create bool
	owner.QueryRow(ctx, "SELECT has_schema_privilege($1, current_schema(), 'CREATE')", migrations.AppRole).Scan(&create)
	if create {
		t.Error("API role may create objects in the schema")
	}
}
