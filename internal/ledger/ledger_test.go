package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/dbtest"
	"ezmonin/internal/ledger"
)

var ctx = context.Background()

func post(db *pgxpool.Pool, p ledger.Posting) (ledger.Result, error) {
	var res ledger.Result
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		res, err = ledger.Post(ctx, tx, p)
		return err
	})
	return res, err
}

func mustPost(t *testing.T, db *pgxpool.Pool, p ledger.Posting) ledger.Result {
	t.Helper()
	res, err := post(db, p)
	if err != nil {
		t.Fatalf("post %s: %v", p.Key, err)
	}
	return res
}

func sys(t *testing.T, db *pgxpool.Pool, code string) int64 {
	t.Helper()
	id, err := ledger.SystemAccount(ctx, db, code)
	if err != nil {
		t.Fatalf("system account %s: %v", code, err)
	}
	return id
}

// newWallet makes Pengirim Siti and opens her MYR wallet.
func newWallet(t *testing.T, db *pgxpool.Pool, phone string) int64 {
	t.Helper()
	var wallet int64
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var sender int64
		if err := tx.QueryRow(ctx, `INSERT INTO senders (name, phone, pin_hash) VALUES ('Siti Rahayu', $1, 'x') RETURNING id`, phone).Scan(&sender); err != nil {
			return err
		}
		var err error
		wallet, err = ledger.OpenWallet(ctx, tx, sender)
		return err
	})
	if err != nil {
		t.Fatalf("open wallet: %v", err)
	}
	return wallet
}

func topUp(t *testing.T, db *pgxpool.Pool, wallet, sen int64, key string) ledger.Result {
	t.Helper()
	return mustPost(t, db, ledger.Posting{Key: key, Kind: "topup", Lines: []ledger.Line{
		{AccountID: sys(t, db, "cash_stripe_myr"), Amount: -sen},
		{AccountID: wallet, Amount: sen},
	}})
}

func balance(t *testing.T, db *pgxpool.Pool, account int64) int64 {
	t.Helper()
	b, err := ledger.Balance(ctx, db, account)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	return b
}

func count(t *testing.T, db *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Money test 1 (AC-4): the same command twice records once.
func TestSameCommandTwiceRecordsOnce(t *testing.T) {
	db := dbtest.New(t)
	wallet := newWallet(t, db, "+60123456789")
	first := topUp(t, db, wallet, 100000, "topup-1")
	if first.Replayed {
		t.Fatal("first post reported as replayed")
	}
	again := topUp(t, db, wallet, 100000, "topup-1")
	if !again.Replayed || again.TxID != first.TxID {
		t.Fatalf("second post %+v, want replay of %d", again, first.TxID)
	}

	// Five at the same moment, like a double tap on a slow phone.
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := post(db, ledger.Posting{Key: "topup-1", Kind: "topup", Lines: []ledger.Line{
				{AccountID: sys(t, db, "cash_stripe_myr"), Amount: -100000},
				{AccountID: wallet, Amount: 100000},
			}})
			if err == nil && res.TxID != first.TxID {
				err = fmt.Errorf("replay pointed at %d, want %d", res.TxID, first.TxID)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, "ledger_transactions"); n != 1 {
		t.Fatalf("%d transactions, want 1", n)
	}
	if b := balance(t, db, wallet); b != 100000 {
		t.Fatalf("wallet %d, want 100000", b)
	}

	_, err := post(db, ledger.Posting{Key: "topup-1", Kind: "topup", Lines: []ledger.Line{
		{AccountID: sys(t, db, "cash_stripe_myr"), Amount: -200000},
		{AccountID: wallet, Amount: 200000},
	}})
	if !errors.Is(err, ledger.ErrKeyReused) {
		t.Fatalf("same key, other amount: %v, want key_reused", err)
	}
}

// Money test 3 (AC-5): withdrawals at the same moment never take the wallet below zero.
func TestConcurrentWithdrawalsNeverGoBelowZero(t *testing.T) {
	db := dbtest.New(t)
	wallet := newWallet(t, db, "+60123456789")
	topUp(t, db, wallet, 10000, "topup-1")
	hold := sys(t, db, "send_hold_myr")

	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	start := make(chan struct{})
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := post(db, ledger.Posting{Key: fmt.Sprintf("send-%d", i), Kind: "send_hold", Lines: []ledger.Line{
				{AccountID: wallet, Amount: -3000},
				{AccountID: hold, Amount: 3000},
			}})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ledger.ErrInsufficientFunds):
				refused++
			default:
				t.Errorf("withdrawal %d: %v", i, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if ok != 3 || refused != 7 {
		t.Fatalf("%d succeeded and %d refused, want 3 and 7", ok, refused)
	}
	if b := balance(t, db, wallet); b != 1000 {
		t.Fatalf("wallet %d, want 1000", b)
	}
}

// runPlanScenario posts the four transactions of plan.md 5.2 and returns Siti's wallet.
func runPlanScenario(t *testing.T, db *pgxpool.Pool) int64 {
	t.Helper()
	wallet := newWallet(t, db, "+60123456789")
	a := func(code string) int64 { return sys(t, db, code) }
	topUp(t, db, wallet, 100000, "topup-1")
	mustPost(t, db, ledger.Posting{Key: "send-1", Kind: "send_hold", Lines: []ledger.Line{
		{AccountID: wallet, Amount: -50500}, {AccountID: a("send_hold_myr"), Amount: 50500},
	}})
	mustPost(t, db, ledger.Posting{Key: "fx-buy-1", Kind: "fx_buy", Lines: []ledger.Line{
		{AccountID: a("fx_position_myr"), Amount: -50000}, {AccountID: a("partner_myr"), Amount: 50000},
		{AccountID: a("partner_idr"), Amount: -1770000}, {AccountID: a("fx_position_idr"), Amount: 1770000},
	}})
	mustPost(t, db, ledger.Posting{Key: "payout-1", Kind: "payout", Lines: []ledger.Line{
		{AccountID: a("send_hold_myr"), Amount: -50500}, {AccountID: a("fx_position_myr"), Amount: 50000},
		{AccountID: a("fee_income_myr"), Amount: 500},
		{AccountID: a("fx_position_idr"), Amount: -1750000}, {AccountID: a("cash_xendit_idr"), Amount: 1750000},
	}})
	return wallet
}

// AC-2: the plan.md 5.2 example, balances worked out by hand in spec.md.
func TestPlanScenarioBalances(t *testing.T) {
	db := dbtest.New(t)
	wallet := runPlanScenario(t, db)
	want := map[string]int64{
		"cash_stripe_myr": -100000, "send_hold_myr": 0, "fx_position_myr": 0, "fee_income_myr": 500,
		"partner_myr": 50000, "fx_position_idr": 20000, "partner_idr": -1770000, "cash_xendit_idr": 1750000,
	}
	for code, w := range want {
		if b := balance(t, db, sys(t, db, code)); b != w {
			t.Errorf("%s = %d, want %d", code, b, w)
		}
	}
	if b := balance(t, db, wallet); b != 49500 {
		t.Errorf("wallet = %d, want 49500", b)
	}
	assertBalancesMatchEntries(t, db)
}

func assertBalancesMatchEntries(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	var off int
	err := db.QueryRow(ctx, `SELECT count(*) FROM ledger_accounts a
		WHERE a.balance <> COALESCE((SELECT sum(amount) FROM ledger_entries e WHERE e.account_id = a.id), 0)`).Scan(&off)
	if err != nil || off != 0 {
		t.Fatalf("%d accounts whose balance differs from their entries (%v)", off, err)
	}
}

// Money test 2 (AC-8): after every kind of movement, all entries sum to zero per currency.
func TestAllEntriesSumToZero(t *testing.T) {
	db := dbtest.New(t)
	wallet := runPlanScenario(t, db)
	hold := mustPost(t, db, ledger.Posting{Key: "send-2", Kind: "send_hold", Lines: []ledger.Line{
		{AccountID: wallet, Amount: -10001}, {AccountID: sys(t, db, "send_hold_myr"), Amount: 10001},
	}})
	if _, err := reverse(db, hold.TxID, "send-2-refund"); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query(ctx, "SELECT currency, sum(amount)::bigint FROM ledger_entries GROUP BY currency ORDER BY currency")
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]int64{}
	for rows.Next() {
		var cur string
		var sum int64
		rows.Scan(&cur, &sum)
		sums[cur] = sum
	}
	if len(sums) != 2 || sums["MYR"] != 0 || sums["IDR"] != 0 {
		t.Fatalf("sums per currency %v, want MYR 0 and IDR 0", sums)
	}
	assertBalancesMatchEntries(t, db)
}

func reverse(db *pgxpool.Pool, original int64, key string) (ledger.Result, error) {
	var res ledger.Result
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		res, err = ledger.Reverse(ctx, tx, original, key)
		return err
	})
	return res, err
}

// AC-3: a posting that does not balance is refused and leaves nothing behind.
func TestUnbalancedPostingsAreRefused(t *testing.T) {
	db := dbtest.New(t)
	wallet := newWallet(t, db, "+60123456789")
	cash, idr := sys(t, db, "cash_stripe_myr"), sys(t, db, "partner_idr")
	cases := []struct {
		name  string
		lines []ledger.Line
		want  error
	}{
		{"sum not zero", []ledger.Line{{cash, -100000}, {wallet, 99999}}, ledger.ErrUnbalanced},
		{"two currencies, each not zero", []ledger.Line{{cash, -100000}, {idr, 100000}}, ledger.ErrUnbalanced},
		{"zero amount", []ledger.Line{{cash, 0}, {wallet, 0}}, ledger.ErrInvalidLine},
		{"one line", []ledger.Line{{wallet, 100000}}, ledger.ErrInvalidLine},
		{"unknown account", []ledger.Line{{cash, -100}, {999999, 100}}, ledger.ErrUnknownAccount},
		{"more than 50 lines", manyLines(cash, wallet, 51), ledger.ErrInvalidLine},
	}
	for i, tc := range cases {
		_, err := post(db, ledger.Posting{Key: fmt.Sprintf("bad-%d", i), Kind: "topup", Lines: tc.lines})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	if n := count(t, db, "ledger_transactions"); n != 0 {
		t.Fatalf("%d transactions left behind", n)
	}

	// Plain SQL that skips the code is refused at commit by the database.
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO ledger_transactions (idempotency_key, kind, request_hash)
			VALUES ('raw-1', 'topup', sha256('x')) RETURNING id`).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO ledger_entries (transaction_id, account_id, currency, amount) VALUES ($1, $2, 'MYR', 100000)", id, wallet)
		return err
	})
	if err == nil {
		t.Fatal("a one-sided entry written with plain SQL was committed")
	}
	if n := count(t, db, "ledger_entries"); n != 0 {
		t.Fatalf("%d entries left behind", n)
	}
	if b := balance(t, db, wallet); b != 0 {
		t.Fatalf("wallet %d after refused SQL, want 0", b)
	}
}

// manyLines alternates -1 and +1 between two accounts, n lines in total (n odd ends unbalanced too).
func manyLines(a, b int64, n int) []ledger.Line {
	lines := make([]ledger.Line, n)
	for i := range lines {
		lines[i] = ledger.Line{AccountID: a, Amount: -1}
		if i%2 == 1 {
			lines[i] = ledger.Line{AccountID: b, Amount: 1}
		}
	}
	return lines
}

// AC-6: records are never changed; the balance only follows entries.
func TestRecordsCannotChange(t *testing.T) {
	db := dbtest.New(t)
	wallet := newWallet(t, db, "+60123456789")
	topUp(t, db, wallet, 100000, "topup-1")
	for _, sql := range []string{
		"UPDATE ledger_entries SET amount = amount * 2",
		"DELETE FROM ledger_entries",
		"TRUNCATE ledger_entries",
		"UPDATE ledger_transactions SET kind = 'payout'",
		"DELETE FROM ledger_transactions",
		"TRUNCATE ledger_transactions CASCADE",
		"UPDATE ledger_accounts SET balance = 999999 WHERE sender_id IS NOT NULL",
		"UPDATE ledger_accounts SET allow_negative = true WHERE sender_id IS NOT NULL",
		// Found by the EZM-5 audit: money without entries, a wallet moved to someone else, swapped system accounts.
		"INSERT INTO ledger_accounts (code, currency, balance) VALUES ('free_money', 'MYR', 500000)",
		"UPDATE ledger_accounts SET sender_id = NULL, code = 'stolen' WHERE sender_id IS NOT NULL",
		"UPDATE ledger_accounts SET code = 'fx_position_idr_old' WHERE code = 'fx_position_idr'",
	} {
		if _, err := db.Exec(ctx, sql); err == nil {
			t.Errorf("%q was allowed", sql)
		}
	}
	// A balanced pair slipped into a transaction committed earlier moves money without a new key.
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO ledger_entries (transaction_id, account_id, currency, amount)
			SELECT t.id, a.id, 'MYR', v.amount FROM ledger_transactions t,
			(VALUES ('cash_stripe_myr', -700), ('send_hold_myr', 700)) AS v(code, amount)
			JOIN ledger_accounts a ON a.code = v.code WHERE t.idempotency_key = 'topup-1'`)
		return err
	})
	if err == nil {
		t.Error("entries were added to a transaction committed earlier")
	}
	if n := count(t, db, "ledger_entries"); n != 2 {
		t.Fatalf("%d entries, want 2", n)
	}
	if b := balance(t, db, wallet); b != 100000 {
		t.Fatalf("wallet %d, want 100000", b)
	}
}

// AC-7: a correction is a reversing transaction, at most once per original.
func TestReverseGivesTheHoldBack(t *testing.T) {
	db := dbtest.New(t)
	wallet := newWallet(t, db, "+60123456789")
	topUp(t, db, wallet, 100000, "topup-1")
	hold := mustPost(t, db, ledger.Posting{Key: "send-1", Kind: "send_hold", Lines: []ledger.Line{
		{AccountID: wallet, Amount: -50500}, {AccountID: sys(t, db, "send_hold_myr"), Amount: 50500},
	}})
	if b := balance(t, db, wallet); b != 49500 {
		t.Fatalf("after hold %d, want 49500", b)
	}

	back, err := reverse(db, hold.TxID, "send-1-refund")
	if err != nil {
		t.Fatal(err)
	}
	if b := balance(t, db, wallet); b != 100000 {
		t.Fatalf("after reversal %d, want 100000", b)
	}
	var points int64
	var kind string
	db.QueryRow(ctx, "SELECT reverses_id, kind FROM ledger_transactions WHERE id = $1", back.TxID).Scan(&points, &kind)
	if points != hold.TxID || kind != "reversal" {
		t.Fatalf("reversal points at %d with kind %q, want %d reversal", points, kind, hold.TxID)
	}

	again, err := reverse(db, hold.TxID, "send-1-refund")
	if err != nil || !again.Replayed || again.TxID != back.TxID {
		t.Fatalf("same reversal key again: %+v %v, want replay", again, err)
	}
	if _, err := reverse(db, hold.TxID, "send-1-refund-b"); !errors.Is(err, ledger.ErrAlreadyReversed) {
		t.Fatalf("second reversal: %v, want already_reversed", err)
	}
	// A reversal is final: undoing it would charge Siti again without a new command.
	if _, err := reverse(db, back.TxID, "undo-refund"); !errors.Is(err, ledger.ErrReversalFinal) {
		t.Fatalf("reverse a reversal: %v, want reversal_final", err)
	}
	if _, err := reverse(db, 999999, "nothing"); !errors.Is(err, ledger.ErrNotFound) {
		t.Fatalf("reverse unknown: %v, want not_found", err)
	}
	if b := balance(t, db, wallet); b != 100000 {
		t.Fatalf("wallet %d, want 100000", b)
	}
}

// EZM-19 AC-2: the API role cannot go around the ledger rules.
func TestAPIRoleCannotGoAroundTheLedger(t *testing.T) {
	owner := dbtest.New(t)
	app := dbtest.App(t, owner)
	wallet := newWallet(t, owner, "+60123456789")
	topUp(t, owner, wallet, 5000, "topup-1")

	attempts := []string{
		"UPDATE ledger_accounts SET balance = balance + 100000",
		"UPDATE ledger_entries SET amount = amount * 2",
		"DELETE FROM ledger_entries",
		"TRUNCATE ledger_entries",
		"ALTER TABLE ledger_entries DISABLE TRIGGER ALL",
		"SET session_replication_role = replica",
		"CREATE FUNCTION steal() RETURNS int LANGUAGE sql AS 'SELECT 1'",
	}
	for _, sql := range attempts {
		_, err := app.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: got %v, want SQLSTATE 42501", sql, err)
		}
	}
	if b := balance(t, owner, wallet); b != 5000 {
		t.Fatalf("wallet %d, want 5000", b)
	}
}

// EZM-19 AC-3: posting still moves balances when the API role records it.
func TestAPIRoleStillPosts(t *testing.T) {
	owner := dbtest.New(t)
	app := dbtest.App(t, owner)
	wallet := newWallet(t, app, "+60123456789")
	topUp(t, app, wallet, 5000, "topup-1")
	if b := balance(t, app, wallet); b != 5000 {
		t.Fatalf("wallet %d, want 5000", b)
	}
	if b := balance(t, app, sys(t, app, "cash_stripe_myr")); b != -5000 {
		t.Fatalf("cash %d, want -5000", b)
	}
}

// EZM-19 audit: a temp table named like a ledger table must not fool the balance check, which
// looks the table up by name at commit.
func TestAPIRoleCannotFoolTheBalanceCheck(t *testing.T) {
	owner := dbtest.New(t)
	app := dbtest.App(t, owner)
	wallet := newWallet(t, owner, "+60123456789")
	var schema string
	if err := owner.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	real := pgx.Identifier{schema}.Sanitize()
	err := pgx.BeginFunc(ctx, app, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE ledger_entries (transaction_id bigint, currency text, amount bigint)`); err != nil {
			return err
		}
		var txID int64
		if err := tx.QueryRow(ctx, `INSERT INTO `+real+`.ledger_transactions (idempotency_key, kind, request_hash)
			VALUES ('free-money', 'topup', decode(repeat('00', 32), 'hex')) RETURNING id`).Scan(&txID); err != nil {
			return err
		}
		// A balanced pair only in the temp table, and one line alone in the real one.
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries VALUES ($1, 'MYR', 100000), ($1, 'MYR', -100000)`, txID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO `+real+`.ledger_entries (transaction_id, account_id, currency, amount) VALUES ($1, $2, 'MYR', 100000)`, txID, wallet)
		return err
	})
	if err == nil {
		t.Fatal("an unbalanced transaction was committed")
	}
	if b := balance(t, owner, wallet); b != 0 {
		t.Fatalf("wallet %d, want 0", b)
	}
	var pgErr *pgconn.PgError
	if _, err := app.Exec(ctx, "CREATE TEMP TABLE scratch (x int)"); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("temp table: got %v, want SQLSTATE 42501", err)
	}
}
