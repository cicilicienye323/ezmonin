package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"ezmonin/internal/recipient"
)

// maxRecipients is how many recipients one Pengirim may keep.
const maxRecipients = 20

// maxChecks number checks per Pengirim within checkWindow. Each check shows the name a bank has
// for a number, so the number stays small: 10 an hour is too slow to fish names from random numbers.
const (
	maxChecks   = 10
	checkWindow = time.Hour
)

type recipientView struct {
	ID         int64  `json:"id,omitempty"`
	Label      string `json:"label,omitempty"`
	Channel    string `json:"channel"`
	Account    string `json:"account"`
	HolderName string `json:"holder_name"`
}

func (a *authServer) recipientRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/recipients/check", jsonOnly(a.checkRecipient))
	mux.HandleFunc("POST /api/recipients", jsonOnly(a.saveRecipient))
	mux.HandleFunc("GET /api/recipients", a.listRecipients)
}

// numberFields normalizes channel and account, and records any problem in fields.
func numberFields(channel, raw string, fields map[string]string) string {
	number, code := recipient.NormalizeAccount(channel, raw)
	if code == recipient.ErrInvalidChannel {
		fields["channel"] = code
	} else if code != "" {
		fields["account"] = code
	}
	return number
}

// checkRecipient answers with the name the bank has for a number, so the Pengirim can see it is the
// right person before saving. A number she already saved answers with that recipient, uncounted.
func (a *authServer) checkRecipient(w http.ResponseWriter, r *http.Request) {
	who, ok := a.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct{ Channel, Account string }
	if !decode(w, r, &in) {
		return
	}
	fields := map[string]string{}
	v := recipientView{Channel: in.Channel, Account: numberFields(in.Channel, in.Account, fields)}
	if len(fields) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "fields": fields})
		return
	}
	status, problem, err := a.recipientTx(r.Context(), who.id, &v, a.lookupCounted)
	a.answerRecipient(w, "check recipient", v, status, problem, err)
}

// saveRecipient stores a number checked in the last hour, with the bank's name looked up again
// here: the browser never sends the name.
func (a *authServer) saveRecipient(w http.ResponseWriter, r *http.Request) {
	who, ok := a.session(w, r, senderKind)
	if !ok {
		return
	}
	var in struct{ Label, Channel, Account string }
	if !decode(w, r, &in) {
		return
	}
	fields := map[string]string{}
	label, code := recipient.NormalizeLabel(in.Label)
	if code != "" {
		fields["label"] = code
	}
	v := recipientView{Label: label, Channel: in.Channel, Account: numberFields(in.Channel, in.Account, fields)}
	if len(fields) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "fields": fields})
		return
	}
	status, problem, err := a.recipientTx(r.Context(), who.id, &v, a.insertChecked)
	a.answerRecipient(w, "save recipient", v, status, problem, err)
}

func (a *authServer) answerRecipient(w http.ResponseWriter, what string, v recipientView, status int, problem string, err error) {
	switch {
	case err != nil:
		serverError(w, what, err)
	case problem != "":
		writeJSON(w, status, map[string]string{"error": problem})
	default:
		writeJSON(w, status, v)
	}
}

// step is the part of a check or a save after the shared checks; it returns a status, or an
// error code with its status.
type step func(ctx context.Context, tx pgx.Tx, senderID int64, now time.Time, v *recipientView) (int, string, error)

// recipientTx answers 200 with a recipient already saved. Otherwise the 20 limit comes first, so
// that answer never depends on the number, then the step. The sender row lock makes two requests
// at once count one after the other.
func (a *authServer) recipientTx(ctx context.Context, senderID int64, v *recipientView, next step) (int, string, error) {
	status, problem := http.StatusOK, ""
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM senders WHERE id = $1 FOR UPDATE", senderID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id, label, holder_name FROM recipients
			WHERE sender_id = $1 AND channel = $2 AND account_number = $3`, senderID, v.Channel, v.Account).
			Scan(&v.ID, &v.Label, &v.HolderName)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var saved int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM recipients WHERE sender_id = $1", senderID).Scan(&saved); err != nil {
			return err
		}
		if saved >= maxRecipients {
			status, problem = http.StatusConflict, "too_many_recipients"
			return nil
		}
		status, problem, err = next(ctx, tx, senderID, a.now(), v)
		return err
	})
	return status, problem, err
}

// lookupCounted records one check, then asks the bank. A number that is not found counts too.
func (a *authServer) lookupCounted(ctx context.Context, tx pgx.Tx, senderID int64, now time.Time, v *recipientView) (int, string, error) {
	var checks int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM recipient_checks WHERE sender_id = $1 AND checked_at > $2",
		senderID, now.Add(-checkWindow)).Scan(&checks); err != nil {
		return 0, "", err
	}
	if checks >= maxChecks {
		return http.StatusTooManyRequests, "too_many_checks", nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO recipient_checks (sender_id, checked_at, channel, account_number)
		VALUES ($1, $2, $3, $4)`, senderID, now, v.Channel, v.Account); err != nil {
		return 0, "", err
	}
	return lookup(v)
}

// insertChecked saves a number this Pengirim checked within checkWindow, so saving cannot be used
// to see names without being counted.
func (a *authServer) insertChecked(ctx context.Context, tx pgx.Tx, senderID int64, now time.Time, v *recipientView) (int, string, error) {
	var checked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM recipient_checks WHERE sender_id = $1
		AND channel = $2 AND account_number = $3 AND checked_at > $4)`,
		senderID, v.Channel, v.Account, now.Add(-checkWindow)).Scan(&checked); err != nil {
		return 0, "", err
	}
	if !checked {
		return http.StatusConflict, "check_first", nil
	}
	if status, problem, err := lookup(v); problem != "" || err != nil {
		return status, problem, err
	}
	err := tx.QueryRow(ctx, `INSERT INTO recipients (sender_id, label, channel, account_number, holder_name)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, senderID, v.Label, v.Channel, v.Account, v.HolderName).Scan(&v.ID)
	return http.StatusCreated, "", err
}

// lookup fills in the bank's name for v.
func lookup(v *recipientView) (int, string, error) {
	holder, err := recipient.Lookup(v.Channel, v.Account)
	switch {
	case errors.Is(err, recipient.ErrNotFound):
		return http.StatusNotFound, "account_not_found", nil
	case errors.Is(err, recipient.ErrUnavailable):
		return http.StatusServiceUnavailable, "check_unavailable", nil
	case err != nil:
		return 0, "", err
	}
	v.HolderName = holder
	return http.StatusOK, "", nil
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
