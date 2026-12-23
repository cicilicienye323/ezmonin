package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/ledger"
)

// Rupiah stock policy, in whole Rupiah. Available stock is the stock less what held transfers need.
const (
	stockLow    = 10_000_000 // buy when available stock is below Rp10.000.000
	stockTarget = 50_000_000 // up to Rp50.000.000 available
	stockStep   = 1_000_000  // in multiples of Rp1.000.000
	// limit: one purchase is at most Rp500.000.000; a larger backlog is bought over several rounds.
	stockMaxBuy = 500_000_000
	// A purchase never pays more than RM200,000.00, and never at a rate more than 5% from the
	// average of the past 24 hours: a broken feed would otherwise spend any amount of Ringgit.
	// Rp500.000.000 at Rp3.000 per RM is RM166,666.67, so a normal purchase stays below the cap.
	stockMaxSen    = 20_000_000
	stockMaxDrift  = 5 // percent
	stockEvery     = 10 * time.Second
	stockBuysShown = 5
)

// stockServer buys Rupiah from the partner at its fresh rate, and shows the stock to Operators.
type stockServer struct {
	db    *pgxpool.Pool
	auth  *authServer
	rates *rateStore
	now   func() time.Time
}

func (s *stockServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/operator/stock", s.show)
}

func (s *stockServer) run(ctx context.Context) {
	t := time.NewTicker(stockEvery)
	defer t.Stop()
	for {
		if err := s.buyOnce(ctx); err != nil {
			log.Printf("stock round: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// stockLevels reads the stock and the Rupiah that held transfers still need.
func stockLevels(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (stock, waiting int64, err error) {
	err = q.QueryRow(ctx, `SELECT (SELECT balance FROM ledger_accounts WHERE code = 'fx_position_idr'),
		(SELECT coalesce(sum(q.idr_amount), 0) FROM transfers t JOIN quotes q ON q.id = t.quote_id WHERE t.status = 'held')`).
		Scan(&stock, &waiting)
	return stock, waiting, err
}

// buyOnce buys Rupiah when the available stock is below stockLow: lines 6 and 7 of the money model.
// MYR paid = ceil(Rupiah x 10^6 / rate), Rupiah received = floor(sen x rate / 10^6), never less than asked.
func (s *stockServer) buyOnce(ctx context.Context) error {
	tick, fresh := s.rates.fresh()
	if !fresh || tick.PartnerRate <= 0 {
		return nil // never buy at a stale rate
	}
	rate := tick.PartnerRate
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The stock row lock makes rounds go one after the other, so a second round sees the first purchase.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM ledger_accounts WHERE code = 'fx_position_idr' FOR UPDATE"); err != nil {
			return err
		}
		stock, waiting, err := stockLevels(ctx, tx)
		if err != nil {
			return err
		}
		available := stock - waiting
		if available >= stockLow {
			return nil
		}
		want := min((stockTarget-available+stockStep-1)/stockStep*stockStep, stockMaxBuy)
		sen := (want*1_000_000 + rate - 1) / rate
		idr := sen * rate / 1_000_000
		if sen > stockMaxSen {
			log.Printf("stock: not buying Rp%d for %d sen at partner rate %d, above the cap", want, sen, rate)
			return nil
		}
		// The current hour is left out, so a bad rate recorded in it does not vouch for itself.
		var average *int64
		if err := tx.QueryRow(ctx, "SELECT avg(last)::bigint FROM rate_hours WHERE hour > $1 AND hour < date_trunc('hour', $2::timestamptz, 'UTC')",
			s.now().Add(-rateWindow), s.now()).Scan(&average); err != nil {
			return err
		}
		if average != nil && (rate*100 < *average*(100-stockMaxDrift) || rate*100 > *average*(100+stockMaxDrift)) {
			log.Printf("stock: not buying at partner rate %d, more than %d%% from the 24 hour average %d", rate, stockMaxDrift, *average)
			return nil
		}

		accounts := map[string]int64{}
		for _, code := range []string{"fx_position_myr", "partner_myr", "partner_idr", "fx_position_idr"} {
			if accounts[code], err = ledger.SystemAccount(ctx, tx, code); err != nil {
				return err
			}
		}
		res, err := ledger.Post(ctx, tx, ledger.Posting{Key: "fx-buy-" + s.now().UTC().Format("200601021504"), Kind: "fx_buy", Lines: []ledger.Line{
			{AccountID: accounts["fx_position_myr"], Amount: -sen},
			{AccountID: accounts["partner_myr"], Amount: sen},
			{AccountID: accounts["partner_idr"], Amount: -idr},
			{AccountID: accounts["fx_position_idr"], Amount: idr},
		}})
		if errors.Is(err, ledger.ErrKeyReused) {
			return nil // this minute already bought a different amount; the next minute looks again
		}
		if err != nil || res.Replayed {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO stock_buys (ledger_transaction_id, partner_rate, idr, sen) VALUES ($1, $2, $3, $4)",
			res.TxID, rate, idr, sen)
		return err
	})
}

// show is the stock card of the back office.
func (s *stockServer) show(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.auth.session(w, r, operatorKind); !ok {
		return
	}
	ctx := r.Context()
	stock, waiting, err := stockLevels(ctx, s.db)
	if err != nil {
		serverError(w, "stock", err)
		return
	}
	rows, err := s.db.Query(ctx, "SELECT created_at, partner_rate, idr, sen FROM stock_buys ORDER BY id DESC LIMIT $1", stockBuysShown)
	if err != nil {
		serverError(w, "stock buys", err)
		return
	}
	type buyView struct {
		CreatedAt   time.Time `json:"created_at"`
		PartnerRate int64     `json:"partner_rate"`
		IDR         int64     `json:"idr"`
		Sen         int64     `json:"sen"`
	}
	buys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[buyView])
	if err != nil {
		serverError(w, "stock buys", err)
		return
	}
	_, fresh := s.rates.fresh()
	writeJSON(w, http.StatusOK, map[string]any{"stock": stock, "waiting": waiting, "available": stock - waiting,
		"low": stockLow, "target": stockTarget, "rate_fresh": fresh, "buys": buys})
}
