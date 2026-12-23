package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/feed"
)

// officeServer answers the back office. Everything here only reads.
type officeServer struct {
	db   *pgxpool.Pool
	auth *authServer
	now  func() time.Time
}

const (
	ledgerPage    = 50
	ledgerPageMax = 200
	rateWindow    = 24 * time.Hour
	volumeDays    = 14
	rateEvery     = time.Minute
)

// ledgerKinds are the kinds the explorer filters on; anything else is refused before a query.
var ledgerKinds = map[string]bool{"topup": true, "send_hold": true, "payout_reserve": true, "payout": true, "fx_buy": true, "reversal": true}

// malaysia is the time zone of a day in the volume chart. Malaysia has had no daylight saving since 1982.
var malaysia = time.FixedZone("MYT", 8*60*60)

func (s *officeServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/operator/positions", s.operatorOnly(s.positions))
	mux.HandleFunc("GET /api/operator/profit", s.operatorOnly(s.profit))
	mux.HandleFunc("GET /api/operator/ledger", s.operatorOnly(s.ledger))
	mux.HandleFunc("GET /api/operator/rates", s.operatorOnly(s.rates))
	mux.HandleFunc("GET /api/operator/volume", s.operatorOnly(s.volume))
}

func (s *officeServer) operatorOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.auth.session(w, r, operatorKind); ok {
			next(w, r)
		}
	}
}

type positionView struct {
	Code     string `json:"code"`
	Currency string `json:"currency"`
	Balance  int64  `json:"balance"`
}

// positions lists the system accounts and the total of all wallets.
func (s *officeServer) positions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := s.db.Query(ctx, "SELECT code, currency, balance FROM ledger_accounts WHERE code IS NOT NULL ORDER BY id")
	if err != nil {
		serverError(w, "positions", err)
		return
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[positionView])
	if err != nil {
		serverError(w, "positions", err)
		return
	}
	var wallets struct {
		Count   int64 `json:"count"`
		Balance int64 `json:"balance"`
	}
	if err := s.db.QueryRow(ctx, "SELECT count(*), coalesce(sum(balance), 0) FROM ledger_accounts WHERE sender_id IS NOT NULL").
		Scan(&wallets.Count, &wallets.Balance); err != nil {
		serverError(w, "positions", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts, "wallets": wallets})
}

// profit is the fee income and EZMonin's rate margin on paid transfers: the Rupiah the partner
// gives for the amount at the quote's partner rate, less the Rupiah paid out.
func (s *officeServer) profit(w http.ResponseWriter, r *http.Request) {
	var fee, spread, paid int64
	err := s.db.QueryRow(r.Context(), `SELECT
		(SELECT balance FROM ledger_accounts WHERE code = 'fee_income_myr'),
		coalesce(sum(q.amount * q.partner_rate / 1000000 - q.idr_amount), 0), count(*)
		FROM transfers t JOIN quotes q ON q.id = t.quote_id WHERE t.status = 'paid'`).Scan(&fee, &spread, &paid)
	if err != nil {
		serverError(w, "profit", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"fee_income": fee, "fx_spread": spread, "paid_count": paid})
}

type entryView struct {
	Account    *string `json:"account"`
	SenderName *string `json:"sender_name"`
	Currency   string  `json:"currency"`
	Amount     int64   `json:"amount"`
}

type ledgerTxView struct {
	ID         int64       `json:"id"`
	Kind       string      `json:"kind"`
	Key        string      `json:"key"`
	ReversesID *int64      `json:"reverses_id"`
	CreatedAt  time.Time   `json:"created_at"`
	Entries    []entryView `json:"entries"`
}

// ledger pages through transactions, newest first, each with its entries.
func (s *officeServer) ledger(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, before, limit := q.Get("kind"), int64(0), int64(ledgerPage)
	ok := kind == "" || ledgerKinds[kind]
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		ok, before = ok && err == nil && n > 0, n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		ok, limit = ok && err == nil && n >= 1 && n <= ledgerPageMax, n
	}
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_filter"})
		return
	}
	ctx := r.Context()
	// One row more than the page tells whether another page exists.
	// limit: a rare kind scans by id without an index on kind; add (kind, id) past some 100k transactions.
	rows, err := s.db.Query(ctx, `SELECT id, kind, idempotency_key, reverses_id, created_at FROM ledger_transactions
		WHERE ($1 = '' OR kind = $1) AND ($2 = 0 OR id < $2) ORDER BY id DESC LIMIT $3`, kind, before, limit+1)
	if err != nil {
		serverError(w, "ledger", err)
		return
	}
	txs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ledgerTxView, error) {
		var v ledgerTxView
		err := row.Scan(&v.ID, &v.Kind, &v.Key, &v.ReversesID, &v.CreatedAt)
		v.Entries = []entryView{}
		return v, err
	})
	if err != nil {
		serverError(w, "ledger", err)
		return
	}
	reply := map[string]any{}
	if int64(len(txs)) > limit {
		txs = txs[:limit]
		reply["next_before"] = txs[limit-1].ID
	}
	byID := map[int64]int{}
	ids := make([]int64, len(txs))
	for i, t := range txs {
		byID[t.ID], ids[i] = i, t.ID
	}
	rows, err = s.db.Query(ctx, `SELECT e.transaction_id, a.code, s.name, e.currency, e.amount FROM ledger_entries e
		JOIN ledger_accounts a ON a.id = e.account_id LEFT JOIN senders s ON s.id = a.sender_id
		WHERE e.transaction_id = ANY($1) ORDER BY e.id`, ids)
	if err != nil {
		serverError(w, "ledger entries", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var txID int64
		var e entryView
		if err := rows.Scan(&txID, &e.Account, &e.SenderName, &e.Currency, &e.Amount); err != nil {
			serverError(w, "ledger entries", err)
			return
		}
		txs[byID[txID]].Entries = append(txs[byID[txID]].Entries, e)
	}
	if err := rows.Err(); err != nil {
		serverError(w, "ledger entries", err)
		return
	}
	reply["transactions"] = txs
	writeJSON(w, http.StatusOK, reply)
}

// recordRate keeps the lowest, highest and last partner rate of the hour of at. A second record
// in the same minute is not written, so a feed of one tick a second costs one write a minute.
func recordRate(ctx context.Context, db *pgxpool.Pool, at time.Time, partnerRate int64) error {
	_, err := db.Exec(ctx, `INSERT INTO rate_hours (hour, low, high, last, updated_at)
		VALUES (date_trunc('hour', $1::timestamptz, 'UTC'), $2, $2, $2, $1)
		ON CONFLICT (hour) DO UPDATE SET low = least(rate_hours.low, $2), high = greatest(rate_hours.high, $2), last = $2, updated_at = $1
		WHERE date_trunc('minute', rate_hours.updated_at) < date_trunc('minute', $1::timestamptz)`, at, partnerRate)
	return err
}

// recordRates writes the fresh rate once a minute until ctx ends.
func recordRates(ctx context.Context, db *pgxpool.Pool, rates *rateStore) {
	ticker := time.NewTicker(rateEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if t, fresh := rates.fresh(); fresh {
				// The time is the server clock, never the partner's: a tick dated in the future would fake an hour.
				if err := recordRate(ctx, db, rates.now(), t.PartnerRate); err != nil {
					log.Printf("record rate: %v", err)
				}
			}
		}
	}
}

// rates is the partner rate per hour of the last 24 hours, oldest first.
func (s *officeServer) rates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), "SELECT hour, low, high, last FROM rate_hours WHERE hour > $1 ORDER BY hour",
		s.now().Add(-rateWindow))
	if err != nil {
		serverError(w, "rates", err)
		return
	}
	type hourView struct {
		Hour         time.Time `json:"hour"`
		Low          int64     `json:"low"`
		High         int64     `json:"high"`
		Last         int64     `json:"last"`
		CustomerLast int64     `json:"customer_last"`
	}
	hours, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (hourView, error) {
		var h hourView
		err := row.Scan(&h.Hour, &h.Low, &h.High, &h.Last)
		h.CustomerLast = customerRate(h.Last)
		return h, err
	})
	if err != nil {
		serverError(w, "rates", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hours": hours, "scale": feed.Scale})
}

// volume counts transfers per Malaysian day for the last 14 days, oldest first, days without any at zero.
// limit: the join reads every transfer; add a created_at range and an index past some 100k rows.
func (s *officeServer) volume(w http.ResponseWriter, r *http.Request) {
	today := s.now().In(malaysia).Format("2006-01-02")
	rows, err := s.db.Query(r.Context(), `SELECT to_char(d, 'YYYY-MM-DD'),
		count(t.id) FILTER (WHERE t.status = 'paid'), coalesce(sum(q.amount) FILTER (WHERE t.status = 'paid'), 0),
		count(t.id) FILTER (WHERE t.status IN ('failed', 'reversed')), count(t.id) FILTER (WHERE t.status IN ('held', 'sending', 'sent'))
		FROM generate_series($1::date - ($2::int - 1), $1::date, interval '1 day') d
		LEFT JOIN transfers t ON (t.created_at AT TIME ZONE 'Asia/Kuala_Lumpur')::date = d::date
		LEFT JOIN quotes q ON q.id = t.quote_id
		GROUP BY d ORDER BY d`, today, volumeDays)
	if err != nil {
		serverError(w, "volume", err)
		return
	}
	type dayView struct {
		Day         string `json:"day"`
		PaidCount   int64  `json:"paid_count"`
		PaidAmount  int64  `json:"paid_amount"`
		FailedCount int64  `json:"failed_count"`
		OpenCount   int64  `json:"open_count"`
	}
	days, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dayView])
	if err != nil {
		serverError(w, "volume", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days})
}
