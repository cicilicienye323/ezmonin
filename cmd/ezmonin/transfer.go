package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/feed"
	"ezmonin/internal/ledger"
)

// Prices. Rates are at feed.Scale (35000000 = Rp3.500 per RM), amounts in sen.
const (
	sendFee    = 500    // sen, RM5.00 per transfer
	sendMargin = 400000 // Rp40 per RM below the partner rate, EZMonin's margin
	minSend    = 1000   // sen, RM10.00
	maxSend    = 500000 // sen, RM5,000.00
	quoteLife  = 30 * time.Second
	// maxQuotes per Pengirim per hour; each quote is a row.
	maxQuotes = 60
)

// customerRate is the partner rate less the margin, rounded down to whole Rupiah.
func customerRate(partner int64) int64 {
	const rupiah = 10000 // one Rupiah at scale 4
	return (partner - sendMargin) / rupiah * rupiah
}

// rupiahFor is what the family receives: sen x rate / (100 x 10^4), rounded down.
// limit: maxSend 500000 sen x maxRate 10^9 = 5 x 10^14, far below int64; raise either only with that in mind.
func rupiahFor(sen, rate int64) int64 {
	return sen * rate / 1_000_000
}

// transferServer prices quotes from the partner rate and holds the money of a transfer.
type transferServer struct {
	db    *pgxpool.Pool
	auth  *authServer
	rates *rateStore
	now   func() time.Time
}

func (s *transferServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/quotes", jsonOnly(s.quote))
	mux.HandleFunc("POST /api/transfers", jsonOnly(s.send))
	mux.HandleFunc("GET /api/transfers", s.list)
	mux.HandleFunc("GET /api/transfers/{id}", s.get)
}

type quoteView struct {
	ID        int64     `json:"id"`
	Amount    int64     `json:"amount"`
	Fee       int64     `json:"fee"`
	Total     int64     `json:"total"`
	Rate      int64     `json:"rate"`
	Scale     int       `json:"scale"`
	IDRAmount int64     `json:"idr_amount"`
	RateAt    time.Time `json:"rate_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// quote prices an amount from the partner rate and keeps the price for 30 seconds.
func (s *transferServer) quote(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct {
		Amount json.RawMessage `json:"amount"`
	}
	if !decode(w, r, &in) {
		return
	}
	// Only a plain JSON integer: "5000", 50.5 and 5e3 are refused.
	amount, err := strconv.ParseInt(string(in.Amount), 10, 64)
	if err != nil || amount < minSend || amount > maxSend {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_amount"})
		return
	}
	var tick feed.Tick
	fresh := false
	if s.rates != nil {
		tick, fresh = s.rates.fresh()
	}
	rate := customerRate(tick.PartnerRate)
	if !fresh || rate <= 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "rate_unavailable"})
		return
	}

	now := s.now()
	q := quoteView{Amount: amount, Fee: sendFee, Total: amount + sendFee, Rate: rate, Scale: feed.Scale,
		IDRAmount: rupiahFor(amount, rate), RateAt: tick.At, ExpiresAt: now.Add(quoteLife)}
	tooMany := false
	err = pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		// The sender row lock makes the count and the insert one step.
		if _, err := tx.Exec(r.Context(), "SELECT 1 FROM senders WHERE id = $1 FOR UPDATE", who.id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(r.Context(), "SELECT count(*) FROM quotes WHERE sender_id = $1 AND created_at > $2",
			who.id, now.Add(-time.Hour)).Scan(&n); err != nil {
			return err
		}
		if n >= maxQuotes {
			tooMany = true
			return nil
		}
		return tx.QueryRow(r.Context(), `INSERT INTO quotes (sender_id, amount, fee, total, partner_rate, rate, idr_amount, rate_at, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			who.id, q.Amount, q.Fee, q.Total, tick.PartnerRate, q.Rate, q.IDRAmount, q.RateAt, now, q.ExpiresAt).Scan(&q.ID)
	})
	if err != nil {
		serverError(w, "create quote", err)
		return
	}
	if tooMany {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too_many_quotes"})
		return
	}
	writeJSON(w, http.StatusCreated, q)
}

type transferView struct {
	ID          int64         `json:"id"`
	Status      string        `json:"status"`
	Amount      int64         `json:"amount"`
	Fee         int64         `json:"fee"`
	Total       int64         `json:"total"`
	Rate        int64         `json:"rate"`
	Scale       int           `json:"scale"`
	IDRAmount   int64         `json:"idr_amount"`
	RateAt      time.Time     `json:"rate_at"`
	CreatedAt   time.Time     `json:"created_at"`
	SentAt      *time.Time    `json:"sent_at,omitempty"`
	SettledAt   *time.Time    `json:"settled_at,omitempty"`
	ReversedAt  *time.Time    `json:"reversed_at,omitempty"`
	FailureCode string        `json:"failure_code,omitempty"`
	Notice      string        `json:"notice,omitempty"`
	Recipient   recipientView `json:"recipient"`
}

// sendProblem is a refusal found inside the send transaction; the transaction rolls back.
type sendProblem struct {
	status int
	code   string
}

func (p *sendProblem) Error() string { return p.code }

// send holds the quote's total from the wallet for one of the Pengirim's recipients. One browser
// key is one transfer and one quote is one transfer, so a double press or a retry after a lost
// reply holds the money once.
func (s *transferServer) send(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct {
		QuoteID     int64  `json:"quote_id"`
		RecipientID int64  `json:"recipient_id"`
		PIN         string `json:"pin"`
		Key         string `json:"key"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !topupKey.MatchString(in.Key) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_key"})
		return
	}
	ctx := r.Context()

	// A retry of a transfer already made answers it, before the slow PIN check.
	if v, found, err := s.byKey(ctx, who.id, in.Key); err != nil {
		serverError(w, "find transfer", err)
		return
	} else if found {
		s.replay(w, v, in.QuoteID, in.RecipientID)
		return
	}

	_, result, until, err := s.auth.checkSecret(ctx, senderKind, who.key, in.PIN, nil)
	switch {
	case err != nil:
		serverError(w, "check pin", err)
		return
	case result == attemptLocked:
		lockedReply(w, until)
		return
	case result == attemptWrong:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong_pin"})
		return
	}

	var id int64
	replayed := false
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var expires time.Time
		var total int64
		// The quote row lock makes presses of the same quote go one after the other.
		err := tx.QueryRow(ctx, "SELECT total, expires_at FROM quotes WHERE id = $1 AND sender_id = $2 FOR UPDATE",
			in.QuoteID, who.id).Scan(&total, &expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return &sendProblem{http.StatusNotFound, "quote_not_found"}
		}
		if err != nil {
			return err
		}
		var usedKey string
		err = tx.QueryRow(ctx, "SELECT id, request_key FROM transfers WHERE quote_id = $1", in.QuoteID).Scan(&id, &usedKey)
		if err == nil {
			if usedKey == in.Key {
				replayed = true // the same press arrived twice at once
				return nil
			}
			return &sendProblem{http.StatusConflict, "quote_used"}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if s.now().After(expires) {
			return &sendProblem{http.StatusConflict, "quote_expired"}
		}
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM recipients WHERE id = $1 AND sender_id = $2)",
			in.RecipientID, who.id).Scan(&mine); err != nil {
			return err
		}
		if !mine {
			return &sendProblem{http.StatusNotFound, "recipient_not_found"}
		}
		err = tx.QueryRow(ctx, `INSERT INTO transfers (sender_id, request_key, quote_id, recipient_id)
			VALUES ($1, $2, $3, $4) ON CONFLICT (sender_id, request_key) DO NOTHING RETURNING id`,
			who.id, in.Key, in.QuoteID, in.RecipientID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// The same key was used at the same moment with another quote.
			return &sendProblem{http.StatusConflict, "key_reused"}
		}
		if err != nil {
			return err
		}
		return s.hold(ctx, tx, who.id, id, total)
	})
	var problem *sendProblem
	if errors.As(err, &problem) {
		writeJSON(w, problem.status, map[string]string{"error": problem.code})
		return
	}
	if errors.Is(err, ledger.ErrInsufficientFunds) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "insufficient_funds"})
		return
	}
	if err != nil {
		serverError(w, "send", err)
		return
	}
	v, _, err := s.byID(ctx, who.id, id)
	if err != nil {
		serverError(w, "read transfer", err)
		return
	}
	if replayed {
		s.replay(w, v, in.QuoteID, in.RecipientID)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

// hold records line 2 of the money model: the total leaves the wallet into send_hold_myr.
func (s *transferServer) hold(ctx context.Context, tx pgx.Tx, senderID, transferID, total int64) error {
	wallet, _, err := ledger.Wallet(ctx, tx, senderID)
	if err != nil {
		return err
	}
	held, err := ledger.SystemAccount(ctx, tx, "send_hold_myr")
	if err != nil {
		return err
	}
	res, err := ledger.Post(ctx, tx, ledger.Posting{
		Key:  fmt.Sprintf("send-%d", transferID),
		Kind: "send_hold",
		Lines: []ledger.Line{
			{AccountID: wallet, Amount: -total},
			{AccountID: held, Amount: total},
		},
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE transfers SET ledger_transaction_id = $2 WHERE id = $1", transferID, res.TxID)
	return err
}

// replay answers a press that was already recorded: 200 when it asked for the same thing.
func (s *transferServer) replay(w http.ResponseWriter, v storedTransfer, quoteID, recipientID int64) {
	if v.quoteID != quoteID || v.Recipient.ID != recipientID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "key_reused"})
		return
	}
	writeJSON(w, http.StatusOK, v.transferView)
}

// storedTransfer is a transfer with the quote it was made from.
type storedTransfer struct {
	transferView
	quoteID int64
}

const transferSelect = `SELECT t.id, t.status, coalesce(t.failure_code, ''), q.amount, q.fee, q.total, q.rate, q.idr_amount, q.rate_at,
	t.created_at, t.sent_at, t.settled_at, t.reversed_at, coalesce(n.body, ''), t.quote_id,
	r.id, r.label, r.channel, r.account_number, r.holder_name
	FROM transfers t JOIN quotes q ON q.id = t.quote_id JOIN recipients r ON r.id = t.recipient_id
	LEFT JOIN recipient_notices n ON n.transfer_id = t.id
	WHERE t.sender_id = $1 AND `

// limit: the list shows the newest 20; a full history needs paging.
const transferListSize = 20

func (s *transferServer) byKey(ctx context.Context, senderID int64, key string) (storedTransfer, bool, error) {
	return s.read(ctx, transferSelect+"t.request_key = $2", senderID, key)
}

func (s *transferServer) byID(ctx context.Context, senderID, id int64) (storedTransfer, bool, error) {
	return s.read(ctx, transferSelect+"t.id = $2", senderID, id)
}

func (s *transferServer) read(ctx context.Context, sql string, args ...any) (storedTransfer, bool, error) {
	v, err := scanTransfer(s.db.QueryRow(ctx, sql, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, false, nil
	}
	return v, err == nil, err
}

func scanTransfer(row pgx.Row) (storedTransfer, error) {
	var v storedTransfer
	err := row.Scan(&v.ID, &v.Status, &v.FailureCode, &v.Amount, &v.Fee, &v.Total, &v.Rate, &v.IDRAmount,
		&v.RateAt, &v.CreatedAt, &v.SentAt, &v.SettledAt, &v.ReversedAt, &v.Notice, &v.quoteID, &v.Recipient.ID, &v.Recipient.Label,
		&v.Recipient.Channel, &v.Recipient.Account, &v.Recipient.HolderName)
	v.Scale = feed.Scale
	return v, err
}

// list shows the signed-in Pengirim's own newest transfers.
func (s *transferServer) list(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	rows, err := s.db.Query(r.Context(), transferSelect+"true ORDER BY t.id DESC LIMIT $2", who.id, transferListSize)
	if err != nil {
		serverError(w, "list transfers", err)
		return
	}
	list := []transferView{}
	for rows.Next() {
		v, err := scanTransfer(rows)
		if err != nil {
			rows.Close()
			serverError(w, "list transfers", err)
			return
		}
		list = append(list, v.transferView)
	}
	if err := rows.Err(); err != nil {
		serverError(w, "list transfers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfers": list})
}

// get shows one of the signed-in Pengirim's own transfers. Another person's id is 404, like a missing one.
func (s *transferServer) get(w http.ResponseWriter, r *http.Request) {
	who, ok := s.auth.session(w, r, senderKind)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	v, found, err := s.byID(r.Context(), who.id, id)
	if err != nil {
		serverError(w, "read transfer", err)
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, v.transferView)
}
