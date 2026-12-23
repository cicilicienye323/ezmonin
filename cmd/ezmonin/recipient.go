package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"ezmonin/internal/account"
	"ezmonin/internal/recipient"
)

// maxRecipients is how many recipients one Pengirim may keep.
const maxRecipients = 20

// maxChecks bank name checks per Pengirim within checkWindow. Each check costs money at a real
// provider and each answer leaks a little about a name, so the number stays small.
const (
	maxChecks   = 10
	checkWindow = time.Hour
)

type recipientView struct {
	ID         int64  `json:"id"`
	Label      string `json:"label"`
	Channel    string `json:"channel"`
	Account    string `json:"account"`
	HolderName string `json:"holder_name"`
}

func (a *authServer) recipientRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/recipients", jsonOnly(a.saveRecipient))
	mux.HandleFunc("GET /api/recipients", a.listRecipients)
}

// saveRecipient stores a recipient only when the typed name matches the bank's name, and stores
// the bank's name. A mismatch never shows the bank's name, so numbers cannot be fished for names.
func (a *authServer) saveRecipient(w http.ResponseWriter, r *http.Request) {
	who, ok := a.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct{ Label, Channel, Account, Name string }
	if !decode(w, r, &in) {
		return
	}
	fields := map[string]string{}
	label, code := recipient.NormalizeLabel(in.Label)
	if code != "" {
		fields["label"] = code
	}
	number, code := recipient.NormalizeAccount(in.Channel, in.Account)
	if code == recipient.ErrInvalidChannel {
		fields["channel"] = code
	} else if code != "" {
		fields["account"] = code
	}
	name, code := account.NormalizeName(in.Name)
	if code != "" {
		fields["name"] = code
	}
	if len(fields) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "fields": fields})
		return
	}

	v := recipientView{Label: label, Channel: in.Channel, Account: number}
	status, problem, err := a.storeRecipient(r.Context(), who.id, name, &v)
	if err != nil {
		serverError(w, "save recipient", err)
		return
	}
	if problem != "" {
		writeJSON(w, status, map[string]string{"error": problem})
		return
	}
	writeJSON(w, status, v)
}

// storeRecipient answers 200 with the recipient already saved, or 201 after a name check that
// matched. Otherwise it returns a status and an error code. The order matters: the 20 limit and
// the check limit come before the name check, so neither answer depends on the name.
// The sender row lock makes two saves at once count one after the other.
func (a *authServer) storeRecipient(ctx context.Context, senderID int64, name string, v *recipientView) (int, string, error) {
	status, problem := http.StatusCreated, ""
	fail := func(s int, p string) error { status, problem = s, p; return nil }
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM senders WHERE id = $1 FOR UPDATE", senderID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id, label, holder_name FROM recipients
			WHERE sender_id = $1 AND channel = $2 AND account_number = $3`, senderID, v.Channel, v.Account).
			Scan(&v.ID, &v.Label, &v.HolderName)
		if err == nil {
			status = http.StatusOK
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var saved, checks int
		now := a.now()
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM recipients WHERE sender_id = $1),
			(SELECT count(*) FROM recipient_checks WHERE sender_id = $1 AND checked_at > $2)`,
			senderID, now.Add(-checkWindow)).Scan(&saved, &checks); err != nil {
			return err
		}
		if saved >= maxRecipients {
			return fail(http.StatusConflict, "too_many_recipients")
		}
		if checks >= maxChecks {
			return fail(http.StatusTooManyRequests, "too_many_checks")
		}
		if _, err := tx.Exec(ctx, "INSERT INTO recipient_checks (sender_id, checked_at) VALUES ($1, $2)", senderID, now); err != nil {
			return err
		}

		holder, err := recipient.Lookup(v.Channel, v.Account)
		switch {
		case errors.Is(err, recipient.ErrNotFound):
			return fail(http.StatusNotFound, "account_not_found")
		case errors.Is(err, recipient.ErrUnavailable):
			return fail(http.StatusServiceUnavailable, "check_unavailable")
		case err != nil:
			return err
		}
		if !recipient.Matches(name, holder) {
			return fail(http.StatusUnprocessableEntity, "name_mismatch")
		}
		v.HolderName = holder
		return tx.QueryRow(ctx, `INSERT INTO recipients (sender_id, label, channel, account_number, holder_name)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, senderID, v.Label, v.Channel, v.Account, v.HolderName).Scan(&v.ID)
	})
	return status, problem, err
}

// listRecipients returns the signed-in Pengirim's own recipients, newest first.
func (a *authServer) listRecipients(w http.ResponseWriter, r *http.Request) {
	who, ok := a.session(w, r, senderKind)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := a.db.Query(ctx, `SELECT id, label, channel, account_number, holder_name FROM recipients
		WHERE sender_id = $1 ORDER BY id DESC`, who.id)
	if err != nil {
		serverError(w, "list recipients", err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (recipientView, error) {
		var v recipientView
		err := row.Scan(&v.ID, &v.Label, &v.Channel, &v.Account, &v.HolderName)
		return v, err
	})
	if err != nil {
		serverError(w, "list recipients", err)
		return
	}
	if list == nil {
		list = []recipientView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipients": list})
}
