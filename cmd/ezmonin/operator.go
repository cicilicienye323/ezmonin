package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/account"
)

const (
	operatorCookie = "ezmonin_operator"
	operatorIdle   = 8 * time.Hour // an Operator session ends after 8 hours without a request
)

// Operator sessions live in their own table under their own cookie, so a Pengirim session is never
// even read by an Operator endpoint.
var operatorKind = accountKind{
	accounts: "operators", key: "email", secret: "password_hash",
	sessions: "operator_sessions", owner: "operator_id", cookie: operatorCookie, idle: operatorIdle,
	limit: operatorLoginLimit,
}

type operatorView struct {
	Role  string `json:"role,omitempty"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (a *authServer) operatorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/operator/login", jsonOnly(a.operatorLogin))
	mux.HandleFunc("POST /api/operator/logout", jsonOnly(func(w http.ResponseWriter, r *http.Request) {
		a.endSession(w, r, operatorKind)
	}))
	mux.HandleFunc("GET /api/operator/me", a.operatorMe)
}

func (a *authServer) operatorLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	email, _ := account.NormalizeEmail(in.Email) // "" for text that is not an email
	if who, ok := a.signIn(w, r, operatorKind, email, in.Password); ok {
		writeJSON(w, http.StatusOK, operatorView{Name: who.name, Email: who.key})
	}
}

// operatorMe returns which Operator is signed in, and moves the session end 8 hours ahead.
func (a *authServer) operatorMe(w http.ResponseWriter, r *http.Request) {
	if who, ok := a.session(w, r, operatorKind); ok {
		writeJSON(w, http.StatusOK, operatorView{Role: "operator", Name: who.name, Email: who.key})
	}
}

// createOperator is the create-operator command: the only way an Operator account is made.
// The password is generated and printed once; only its hash is stored.
func createOperator(ctx context.Context, db *pgxpool.Pool, iterations int, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("create-operator", flag.ContinueOnError)
	fs.SetOutput(out)
	rawEmail := fs.String("email", "", "sign-in email, stored in lower case")
	rawName := fs.String("name", "", "full name, 2 to 60 letters")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rawEmail == "" {
		return errors.New("-email is required")
	}
	email, ok := account.NormalizeEmail(*rawEmail)
	if !ok {
		return errors.New("email must look like name@domain, without a display name")
	}
	name, code := account.NormalizeName(*rawName)
	if code != "" {
		return errors.New("name must be 2 to 60 letters, without digits")
	}
	password, err := account.NewPassword()
	if err != nil {
		return err
	}
	hash, err := account.Hash(password, iterations)
	if err != nil {
		return err
	}
	var id int64
	err = db.QueryRow(ctx, `INSERT INTO operators (email, name, password_hash) VALUES ($1, $2, $3)
		ON CONFLICT (email) DO NOTHING RETURNING id`, email, name, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("an operator with this email already exists")
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Operator created: %s (%s)\nPassword (shown once): %s\n", email, name, password)
	return nil
}
