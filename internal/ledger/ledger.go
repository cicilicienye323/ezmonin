// Package ledger records money as double-entry transactions. Every transaction sums to zero per
// currency, amounts are integers in minor units, each command carries a unique key, records are
// never changed, and the database refuses a balance below zero. The database enforces the same
// rules again (migration 003), so plain SQL that skips this package is refused too.
package ledger

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Error codes the API can pass on unchanged.
var (
	ErrUnbalanced        = errors.New("unbalanced")
	ErrInvalidLine       = errors.New("invalid_line")
	ErrUnknownAccount    = errors.New("unknown_account")
	ErrKeyReused         = errors.New("key_reused")
	ErrInsufficientFunds = errors.New("insufficient_funds")
	ErrAlreadyReversed   = errors.New("already_reversed")
	ErrNotFound          = errors.New("not_found")
	ErrReversalFinal     = errors.New("reversal_final")
)

// MaxAmount and MaxLines bound a posting, so its sums never overflow int64 (50 x 10^15 < 9.2 x 10^18).
// limit: 10^15 minor units (RM10 trillion) per line and 50 lines; raise them only together with that bound.
const (
	MaxAmount = 1_000_000_000_000_000
	MaxLines  = 50
)

// Querier is what reads need; *pgxpool.Pool and pgx.Tx both have it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Line moves Amount minor units into the account (negative: out of it).
type Line struct {
	AccountID int64
	Amount    int64
}

// Posting is one command. Key is made by the caller once per intention, never once per click.
type Posting struct {
	Key   string
	Kind  string
	Lines []Line
}

// Result names the recorded transaction. Replayed is true when the key was already used with the
// same lines, so nothing new was recorded.
type Result struct {
	TxID     int64
	Replayed bool
}

// Post records p inside tx. The caller commits; on an error the caller must roll back.
func Post(ctx context.Context, tx pgx.Tx, p Posting) (Result, error) {
	if len(p.Lines) < 2 || len(p.Lines) > MaxLines {
		return Result{}, ErrInvalidLine
	}
	for _, l := range p.Lines {
		if l.Amount == 0 || l.Amount > MaxAmount || l.Amount < -MaxAmount {
			return Result{}, ErrInvalidLine
		}
	}
	currencies, err := currenciesOf(ctx, tx, p.Lines)
	if err != nil {
		return Result{}, err
	}
	sums := map[string]int64{}
	for _, l := range p.Lines {
		sums[currencies[l.AccountID]] += l.Amount
	}
	for _, sum := range sums {
		if sum != 0 {
			return Result{}, ErrUnbalanced
		}
	}
	return record(ctx, tx, p.Key, p.Kind, nil, p.Lines, currencies)
}

// Reverse records a transaction with the opposite lines of original, pointing at it.
// A transaction is reversed at most once; the same key again is a replay. A reversal is final:
// undoing it would move the money again without a new command, so that needs a new posting.
func Reverse(ctx context.Context, tx pgx.Tx, originalID int64, key string) (Result, error) {
	var kind string
	err := tx.QueryRow(ctx, "SELECT kind FROM ledger_transactions WHERE id = $1", originalID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, ErrNotFound
	}
	if err != nil {
		return Result{}, err
	}
	if kind == "reversal" {
		return Result{}, ErrReversalFinal
	}
	rows, err := tx.Query(ctx, "SELECT account_id, currency, amount FROM ledger_entries WHERE transaction_id = $1 ORDER BY id", originalID)
	if err != nil {
		return Result{}, err
	}
	var lines []Line
	currencies := map[int64]string{}
	for rows.Next() {
		var l Line
		var cur string
		if err := rows.Scan(&l.AccountID, &cur, &l.Amount); err != nil {
			return Result{}, err
		}
		l.Amount = -l.Amount
		lines = append(lines, l)
		currencies[l.AccountID] = cur
	}
	if err := rows.Err(); err != nil {
		return Result{}, err
	}
	if len(lines) == 0 {
		return Result{}, ErrNotFound
	}
	return record(ctx, tx, key, "reversal", &originalID, lines, currencies)
}

// currenciesOf looks up each account once and fails if one does not exist.
func currenciesOf(ctx context.Context, tx pgx.Tx, lines []Line) (map[int64]string, error) {
	ids := make([]int64, 0, len(lines))
	for _, l := range lines {
		ids = append(ids, l.AccountID)
	}
	rows, err := tx.Query(ctx, "SELECT id, currency FROM ledger_accounts WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	currencies := map[int64]string{}
	for rows.Next() {
		var id int64
		var cur string
		if err := rows.Scan(&id, &cur); err != nil {
			return nil, err
		}
		currencies[id] = cur
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := currencies[id]; !ok {
			return nil, ErrUnknownAccount
		}
	}
	return currencies, nil
}

// record writes the transaction row and its entries, or replays an earlier one with the same key.
func record(ctx context.Context, tx pgx.Tx, key, kind string, reverses *int64, lines []Line, currencies map[int64]string) (Result, error) {
	// Entries go in account order, so two transactions touching the same accounts lock their
	// rows in the same order and never deadlock.
	sorted := append([]Line(nil), lines...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].AccountID < sorted[j].AccountID })
	hash := requestHash(kind, reverses, sorted)

	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO ledger_transactions (idempotency_key, kind, request_hash, reverses_id)
		VALUES ($1, $2, $3, $4) ON CONFLICT (idempotency_key) DO NOTHING RETURNING id`, key, kind, hash[:], reverses).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		// The key exists. A concurrent first attempt has committed by now: the insert waited for it.
		var stored []byte
		if err := tx.QueryRow(ctx, "SELECT id, request_hash FROM ledger_transactions WHERE idempotency_key = $1", key).Scan(&id, &stored); err != nil {
			return Result{}, err
		}
		if string(stored) != string(hash[:]) {
			return Result{}, ErrKeyReused
		}
		return Result{TxID: id, Replayed: true}, nil
	}
	if isConstraint(err, "23505", "ledger_transactions_reverses_id_key") {
		return Result{}, ErrAlreadyReversed
	}
	if err != nil {
		return Result{}, err
	}
	for _, l := range sorted {
		_, err := tx.Exec(ctx, "INSERT INTO ledger_entries (transaction_id, account_id, currency, amount) VALUES ($1, $2, $3, $4)",
			id, l.AccountID, currencies[l.AccountID], l.Amount)
		if isConstraint(err, "23514", "ledger_accounts_balance_check") {
			return Result{}, ErrInsufficientFunds
		}
		if err != nil {
			return Result{}, err
		}
	}
	return Result{TxID: id}, nil
}

// requestHash identifies what a key was used for, so a reused key with other lines is refused.
func requestHash(kind string, reverses *int64, sorted []Line) [32]byte {
	h := sha256.New()
	fmt.Fprintf(h, "kind=%s\n", kind)
	if reverses != nil {
		fmt.Fprintf(h, "reverses=%d\n", *reverses)
	}
	for _, l := range sorted {
		fmt.Fprintf(h, "%d:%d\n", l.AccountID, l.Amount)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func isConstraint(err error, code, name string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code && pg.ConstraintName == name
}

// SystemAccount returns the id of a system account such as "cash_stripe_myr".
func SystemAccount(ctx context.Context, q Querier, code string) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, "SELECT id FROM ledger_accounts WHERE code = $1", code).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrUnknownAccount
	}
	return id, err
}

// OpenWallet creates the MYR wallet of a Pengirim inside tx, with balance 0.
func OpenWallet(ctx context.Context, tx pgx.Tx, senderID int64) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, "INSERT INTO ledger_accounts (sender_id, currency) VALUES ($1, 'MYR') RETURNING id", senderID).Scan(&id)
	return id, err
}

// Wallet returns the wallet id and balance in sen of a Pengirim.
func Wallet(ctx context.Context, q Querier, senderID int64) (id, balance int64, err error) {
	err = q.QueryRow(ctx, "SELECT id, balance FROM ledger_accounts WHERE sender_id = $1", senderID).Scan(&id, &balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	return id, balance, err
}

// Balance returns an account's balance in minor units.
func Balance(ctx context.Context, q Querier, accountID int64) (int64, error) {
	var b int64
	err := q.QueryRow(ctx, "SELECT balance FROM ledger_accounts WHERE id = $1", accountID).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return b, err
}
