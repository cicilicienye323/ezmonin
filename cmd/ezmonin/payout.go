package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/ledger"
	"ezmonin/internal/recipient"
)

const (
	payoutEvery     = 5 * time.Second
	payoutBatch     = 20 // transfers per state per round
	xenditBase      = "https://api.xendit.co"
	maxXenditBytes  = 64 << 10
	maxWebhookBody  = 64 << 10
	xenditCallTimer = 20 * time.Second
)

// failureCode is what a Xendit failure or error code must look like before it is stored.
var failureCode = regexp.MustCompile(`^[A-Z_]{1,60}$`)

// xenditSettingsError refuses settings that could move real money, or that trust the fake
// callback token anyone can read in this repo outside a local run against cmd/fakexendit.
func xenditSettingsError(key, token, apiBase string) error {
	if key != "" && !strings.HasPrefix(key, "xnd_development_") {
		return errors.New("XENDIT_SECRET_KEY must be a development key (xnd_development_)")
	}
	if strings.HasPrefix(token, "fake") {
		u, err := url.Parse(apiBase)
		if err != nil || apiBase == "" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
			return errors.New("the fake XENDIT_CALLBACK_TOKEN is only allowed with XENDIT_API_BASE on 127.0.0.1 (cmd/fakexendit)")
		}
	}
	return nil
}

// xenditPayout is the part of a Xendit Payouts v2 payout EZMonin reads.
type xenditPayout struct {
	ID          string `json:"id"`
	ReferenceID string `json:"reference_id"`
	Status      string `json:"status"`
	FailureCode string `json:"failure_code"`
}

// xenditRefused is a create that Xendit answered with a 4xx: it will not succeed if asked again.
type xenditRefused struct{ code string }

func (e *xenditRefused) Error() string { return "xendit refused: " + e.code }

// xenditClient calls Xendit Payouts v2 with the secret key as the Basic auth user name.
type xenditClient struct {
	key  string
	base string
	http *http.Client
}

func newXenditClient(key, base string) *xenditClient {
	if key == "" {
		return nil
	}
	if base == "" {
		base = xenditBase
	}
	return &xenditClient{key: key, base: strings.TrimSuffix(base, "/"), http: &http.Client{Timeout: xenditCallTimer}}
}

type payoutRequest struct {
	ReferenceID       string `json:"reference_id"`
	ChannelCode       string `json:"channel_code"`
	ChannelProperties struct {
		AccountNumber     string `json:"account_number"`
		AccountHolderName string `json:"account_holder_name"`
	} `json:"channel_properties"`
	Amount      int64  `json:"amount"`
	Currency    string `json:"currency"`
	Description string `json:"description"`
}

func (c *xenditClient) do(ctx context.Context, method, path, key string, body any) (xenditPayout, error) {
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, &buf)
	if err != nil {
		return xenditPayout{}, err
	}
	req.SetBasicAuth(c.key, "")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-key", key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return xenditPayout{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxXenditBytes))
	if err != nil {
		return xenditPayout{}, err
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusBadRequest {
		// Only a 400 says this payout can never be made. A 409 can mean the same key is still
		// being worked on, and 401, 403 or 404 a key or setting to fix: the money stays held
		// and the payout is asked again later with the same key.
		return xenditPayout{}, fmt.Errorf("xendit %s %s: %d %s", method, path, res.StatusCode, data)
	}
	if res.StatusCode == http.StatusBadRequest {
		var e struct {
			ErrorCode string `json:"error_code"`
		}
		json.Unmarshal(data, &e)
		if !failureCode.MatchString(e.ErrorCode) {
			e.ErrorCode = "XENDIT_REFUSED"
		}
		return xenditPayout{}, &xenditRefused{code: e.ErrorCode}
	}
	var p xenditPayout
	if err := json.Unmarshal(data, &p); err != nil || p.ID == "" {
		return xenditPayout{}, fmt.Errorf("xendit %s %s: unreadable reply %q", method, path, data)
	}
	return p, nil
}

// payoutServer pays transfers out through Xendit and settles their ledger when Xendit is final.
type payoutServer struct {
	db     *pgxpool.Pool
	xendit *xenditClient // nil when XENDIT_SECRET_KEY is not set: payouts are off
	token  string        // XENDIT_CALLBACK_TOKEN
}

func (p *payoutServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/xendit/webhook", p.webhook)
}

// run does a round every payoutEvery until ctx ends.
func (p *payoutServer) run(ctx context.Context) {
	t := time.NewTicker(payoutEvery)
	defer t.Stop()
	for {
		if err := p.runOnce(ctx); err != nil {
			log.Printf("payout round: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// runOnce asks Xendit about payouts in flight, asks again for those it never answered, and
// starts payouts for held transfers, oldest first, while there is Rupiah stock. A transfer that
// got no final answer moves to the back of its queue; when Xendit does not answer a new payout,
// no more Rupiah is reserved this round.
func (p *payoutServer) runOnce(ctx context.Context) error {
	if p.xendit == nil {
		return nil
	}
	for _, step := range []struct {
		status string
		try    func(context.Context, int64) error
	}{{"sent", p.check}, {"sending", p.create}} {
		ids, err := p.ids(ctx, step.status)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := step.try(ctx, id); err != nil {
				log.Printf("payout %s transfer %d: %v", step.status, id, err)
				p.later(ctx, id)
			}
		}
	}
	for range payoutBatch {
		id, ok, err := p.reserve(ctx)
		if err != nil || !ok {
			return err
		}
		if err := p.create(ctx, id); err != nil {
			log.Printf("payout create transfer %d: %v", id, err)
			p.later(ctx, id)
			return nil
		}
	}
	return nil
}

// later moves a transfer to the back of its queue.
func (p *payoutServer) later(ctx context.Context, id int64) {
	if _, err := p.db.Exec(ctx, "UPDATE transfers SET updated_at = now() WHERE id = $1", id); err != nil {
		log.Printf("payout transfer %d: %v", id, err)
	}
}

func (p *payoutServer) ids(ctx context.Context, status string) ([]int64, error) {
	// Least recently tried first, so a few stuck transfers never keep the others waiting.
	rows, err := p.db.Query(ctx, "SELECT id FROM transfers WHERE status = $1 ORDER BY updated_at, id LIMIT $2", status, payoutBatch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// reserve takes the oldest held transfer and sets its Rupiah aside from the stock. Without stock
// it changes nothing and says so; the transfer waits for the next round.
func (p *payoutServer) reserve(ctx context.Context) (int64, bool, error) {
	var id int64
	found := false
	err := pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		var idr int64
		// SKIP LOCKED: two rounds at once never take the same transfer.
		err := tx.QueryRow(ctx, `SELECT t.id, q.idr_amount FROM transfers t JOIN quotes q ON q.id = t.quote_id
			WHERE t.status = 'held' ORDER BY t.id LIMIT 1 FOR UPDATE OF t SKIP LOCKED`).Scan(&id, &idr)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		stock, err := ledger.SystemAccount(ctx, tx, "fx_position_idr")
		if err != nil {
			return err
		}
		out, err := ledger.SystemAccount(ctx, tx, "cash_xendit_idr")
		if err != nil {
			return err
		}
		res, err := ledger.Post(ctx, tx, ledger.Posting{Key: fmt.Sprintf("payout-reserve-%d", id), Kind: "payout_reserve",
			Lines: []ledger.Line{{AccountID: stock, Amount: -idr}, {AccountID: out, Amount: idr}}})
		if err != nil {
			return err
		}
		found = true
		_, err = tx.Exec(ctx, `UPDATE transfers SET status = 'sending', reserve_transaction_id = $2, updated_at = now()
			WHERE id = $1`, id, res.TxID)
		return err
	})
	if errors.Is(err, ledger.ErrInsufficientFunds) {
		return 0, false, nil
	}
	return id, found && err == nil, err
}

// create asks Xendit for the payout of a sending transfer. The Idempotency-key is the same on
// every try, so a reply lost on the way makes no second payout.
func (p *payoutServer) create(ctx context.Context, id int64) error {
	var req payoutRequest
	var key string
	err := p.db.QueryRow(ctx, `SELECT t.request_key, r.channel, r.account_number, r.holder_name, q.idr_amount
		FROM transfers t JOIN quotes q ON q.id = t.quote_id JOIN recipients r ON r.id = t.recipient_id
		WHERE t.id = $1 AND t.status = 'sending'`, id).
		Scan(&key, &req.ChannelCode, &req.ChannelProperties.AccountNumber, &req.ChannelProperties.AccountHolderName, &req.Amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // another round got to it first
	}
	if err != nil {
		return err
	}
	req.ReferenceID = fmt.Sprintf("ezm-%d-%s", id, key)
	req.Currency = "IDR"
	req.Description = fmt.Sprintf("EZMonin %d", id) // BRI shows at most 29 characters

	payout, err := p.xendit.do(ctx, "POST", "/v2/payouts", payoutKey(id, req.ReferenceID), req)
	var refused *xenditRefused
	if errors.As(err, &refused) {
		return p.refund(ctx, id, refused.code)
	}
	if err != nil {
		return err // stays sending; the next round asks again with the same key
	}
	if payout.ReferenceID != req.ReferenceID {
		return fmt.Errorf("xendit answered key %s with payout %s for %q", payoutKey(id, req.ReferenceID), payout.ID, payout.ReferenceID)
	}
	if _, err := p.db.Exec(ctx, `UPDATE transfers SET status = 'sent', xendit_payout_id = $2, sent_at = now(), updated_at = now()
		WHERE id = $1 AND status = 'sending'`, id, payout.ID); err != nil {
		return err
	}
	return p.settle(ctx, id, payout)
}

// check reads a sent or paid payout from Xendit. A sent transfer settles when the payout is final;
// a paid one is reversed when Xendit reversed its payout afterwards.
func (p *payoutServer) check(ctx context.Context, id int64) error {
	var payoutID, status string
	err := p.db.QueryRow(ctx, "SELECT xendit_payout_id, status FROM transfers WHERE id = $1 AND status IN ('sent', 'paid')", id).
		Scan(&payoutID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	payout, err := p.xendit.do(ctx, "GET", "/v2/payouts/"+url.PathEscape(payoutID), "", nil)
	if err != nil {
		return err
	}
	if status == "paid" {
		if payout.Status == "REVERSED" {
			return p.reverse(ctx, id)
		}
		return nil
	}
	return p.settle(ctx, id, payout)
}

// settle acts on a final status. Anything else waits for the next check.
func (p *payoutServer) settle(ctx context.Context, id int64, payout xenditPayout) error {
	switch payout.Status {
	case "SUCCEEDED":
		return p.pay(ctx, id)
	// REVERSED here means the payout ended before EZMonin saw it succeed: no Rupiah arrived.
	// A paid transfer reversed later goes through reverse instead.
	case "FAILED", "CANCELLED", "REVERSED":
		code := payout.FailureCode
		if !failureCode.MatchString(code) {
			code = payout.Status
		}
		if err := p.refund(ctx, id, code); err != nil {
			return err
		}
		// Another call may have paid it since this one read it as sent; refund then left it alone,
		// and paid transfers are never polled again. reverse does nothing unless it is paid.
		if payout.Status == "REVERSED" {
			return p.reverse(ctx, id)
		}
	}
	return nil
}

// pay closes the hold: lines 3 and 4 of the money model. The Rupiah left at reserve.
// It also records the simulated message the recipient's bank or e-wallet would send.
func (p *payoutServer) pay(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		var amount, fee, total, idr int64
		var channel, account, sender string
		err := tx.QueryRow(ctx, `SELECT q.amount, q.fee, q.total, q.idr_amount, r.channel, r.account_number, s.name
			FROM transfers t JOIN quotes q ON q.id = t.quote_id JOIN recipients r ON r.id = t.recipient_id JOIN senders s ON s.id = t.sender_id
			WHERE t.id = $1 AND t.status = 'sent' FOR UPDATE OF t`, id).Scan(&amount, &fee, &total, &idr, &channel, &account, &sender)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already settled
		}
		if err != nil {
			return err
		}
		accounts := map[string]int64{}
		for _, code := range []string{"send_hold_myr", "fx_position_myr", "fee_income_myr"} {
			if accounts[code], err = ledger.SystemAccount(ctx, tx, code); err != nil {
				return err
			}
		}
		res, err := ledger.Post(ctx, tx, ledger.Posting{Key: fmt.Sprintf("payout-%d", id), Kind: "payout", Lines: []ledger.Line{
			{AccountID: accounts["send_hold_myr"], Amount: -total},
			{AccountID: accounts["fx_position_myr"], Amount: amount},
			{AccountID: accounts["fee_income_myr"], Amount: fee},
		}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE transfers SET status = 'paid', payout_transaction_id = $2, settled_at = now(), updated_at = now()
			WHERE id = $1`, id, res.TxID); err != nil {
			return err
		}
		// In the same transaction as paid, so the recipient hears of it exactly once.
		_, err = tx.Exec(ctx, "INSERT INTO recipient_notices (transfer_id, channel, body) VALUES ($1, $2, $3)",
			id, channel, recipientNotice(channel, account, sender, idr))
		return err
	})
}

// recipientNotice is the message the recipient's bank or e-wallet would show, always in Indonesian.
// No real message is sent.
func recipientNotice(channel, account, sender string, idr int64) string {
	from := "EZMONIN / " + strings.ToUpper(sender)
	switch channel {
	case recipient.DANA:
		return fmt.Sprintf("DANA: Saldo masuk Rp%s dari %s.", formatRupiah(idr), from)
	case recipient.GoPay:
		return fmt.Sprintf("GoPay: Saldo masuk Rp%s dari %s.", formatRupiah(idr), from)
	}
	return fmt.Sprintf("Dana masuk Rp%s ke rek ****%s dari %s.", formatRupiah(idr), account[max(len(account)-4, 0):], from)
}

// formatRupiah writes whole Rupiah with dots between thousands: 1750000 is "1.750.000".
func formatRupiah(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

// refund undoes a payout that will not happen: the hold goes back to the wallet and the
// reserved Rupiah back to the stock, both as reversals of the original transactions.
func (p *payoutServer) refund(ctx context.Context, id int64, code string) error {
	return pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		var hold, reserve int64
		err := tx.QueryRow(ctx, `SELECT ledger_transaction_id, reserve_transaction_id FROM transfers
			WHERE id = $1 AND status IN ('sending', 'sent') FOR UPDATE`, id).Scan(&hold, &reserve)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		back, err := ledger.Reverse(ctx, tx, hold, fmt.Sprintf("refund-%d", id))
		if err != nil {
			return err
		}
		if _, err := ledger.Reverse(ctx, tx, reserve, fmt.Sprintf("unreserve-%d", id)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE transfers SET status = 'failed', failure_code = $2, refund_transaction_id = $3, settled_at = now(), updated_at = now()
			WHERE id = $1`, id, code, back.TxID)
		return err
	})
}

// reverse undoes a paid transfer whose payout Xendit reversed afterwards: the payout, the hold and
// the reserve are each put back, so the full total returns to the wallet and the Rupiah to the stock.
func (p *payoutServer) reverse(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, p.db, func(tx pgx.Tx) error {
		var hold, reserve, paid int64
		err := tx.QueryRow(ctx, `SELECT ledger_transaction_id, reserve_transaction_id, payout_transaction_id FROM transfers
			WHERE id = $1 AND status = 'paid' FOR UPDATE`, id).Scan(&hold, &reserve, &paid)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already reversed
		}
		if err != nil {
			return err
		}
		// The payout first: it moves the total back into send_hold_myr, which the hold reversal empties.
		undone, err := ledger.Reverse(ctx, tx, paid, fmt.Sprintf("payout-back-%d", id))
		if err != nil {
			return err
		}
		back, err := ledger.Reverse(ctx, tx, hold, fmt.Sprintf("refund-%d", id))
		if err != nil {
			return err
		}
		if _, err := ledger.Reverse(ctx, tx, reserve, fmt.Sprintf("unreserve-%d", id)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE transfers SET status = 'reversed', failure_code = 'REVERSED', refund_transaction_id = $2,
			reversal_transaction_id = $3, reversed_at = now(), updated_at = now() WHERE id = $1`, id, back.TxID, undone.TxID)
		return err
	})
}

// webhook trusts only the token. The body names a payout; its status is read from Xendit.
func (p *payoutServer) webhook(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("x-callback-token")
	if p.token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(p.token)) != 1 {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "bad_token"})
		return
	}
	var in struct {
		ID   string `json:"id"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	json.NewDecoder(io.LimitReader(r.Body, maxWebhookBody)).Decode(&in)
	payoutID := in.Data.ID
	if payoutID == "" {
		payoutID = in.ID
	}
	var id int64
	err := p.db.QueryRow(r.Context(), "SELECT id FROM transfers WHERE xendit_payout_id = $1 AND status IN ('sent', 'paid')", payoutID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) || p.xendit == nil {
		w.WriteHeader(http.StatusOK) // unknown or already settled: Xendit can stop sending it
		return
	}
	if err != nil {
		serverError(w, "xendit webhook", err)
		return
	}
	if err := p.check(r.Context(), id); err != nil {
		log.Printf("xendit webhook for transfer %d: %v", id, err)
		// 500 makes Xendit send it again; the worker also checks every round.
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	w.WriteHeader(http.StatusOK)
}

// payoutKey is the Idempotency-key of a transfer's payout: the same on every try, and different
// for a transfer with the same id in another database (after a local reset, or another
// environment on the same Xendit account), because the reference holds the browser key.
// 7 + 19 + 1 + 32 characters stay under Xendit's 100.
func payoutKey(id int64, reference string) string {
	sum := sha256.Sum256([]byte(reference))
	return fmt.Sprintf("payout-%d-%x", id, sum[:16])
}
