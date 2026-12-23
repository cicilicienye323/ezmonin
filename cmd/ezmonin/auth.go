package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/account"
	"ezmonin/internal/ledger"
)

const (
	sessionCookie = "ezmonin_session"
	senderIdle    = 7 * 24 * time.Hour // a Pengirim session ends after 7 days without a request
	maxBodyBytes  = 4 << 10
)

// accountKind names the tables, cookie and idle time of one kind of account.
// Every field is a constant from this file, never input, so it is safe inside SQL text.
type accountKind struct {
	accounts string // table of accounts
	key      string // column the account signs in with
	secret   string // column with the PBKDF2 hash
	sessions string // table of sessions
	owner    string // column in sessions pointing at the account
	cookie   string
	idle     time.Duration
	limit    ipLimit // attempts to sign in per client address
}

var senderKind = accountKind{
	accounts: "senders", key: "phone", secret: "pin_hash",
	sessions: "sessions", owner: "sender_id", cookie: sessionCookie, idle: senderIdle, limit: loginLimit,
}

// authServer signs Pengirim and Operators in, and keeps their sessions.
type authServer struct {
	db         *pgxpool.Pool
	now        func() time.Time
	iterations int // PBKDF2 cost; tests lower it

	limits  ipLimiter
	proxies []netip.Prefix // TRUSTED_PROXIES; loopback is always trusted

	dummyOnce sync.Once
	dummy     string
}

func (a *authServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/signup", jsonOnly(a.signup))
	mux.HandleFunc("POST /api/login", jsonOnly(a.login))
	mux.HandleFunc("POST /api/logout", jsonOnly(a.logout))
	mux.HandleFunc("GET /api/me", a.me)
	mux.HandleFunc("GET /api/wallet", a.wallet)
	a.operatorRoutes(mux)
	a.recipientRoutes(mux)
}

// accountRef is who a sign-in or session belongs to.
type accountRef struct {
	id   int64
	name string
	key  string // phone for a Pengirim, email for an Operator
}

func (a *authServer) logout(w http.ResponseWriter, r *http.Request) { a.endSession(w, r, senderKind) }

// endSession deletes this browser's session and clears the cookie. Without a session it still answers 204.
func (a *authServer) endSession(w http.ResponseWriter, r *http.Request, k accountKind) {
	if c, err := r.Cookie(k.cookie); err == nil {
		q := fmt.Sprintf("DELETE FROM %s WHERE token_hash = $1", k.sessions)
		if _, err := a.db.Exec(r.Context(), q, hashToken(c.Value)); err != nil {
			serverError(w, "logout", err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: k.cookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r)})
	w.WriteHeader(http.StatusNoContent)
}

const maxFailedAttempts = 5

// lockFor is how long the account locks at a tier: 15 minutes, then 1 hour, then 24 hours each time.
func lockFor(level int) time.Duration {
	switch level {
	case 0:
		return 15 * time.Minute
	case 1:
		return time.Hour
	default:
		return 24 * time.Hour
	}
}

// dummyHash is verified for unknown accounts, so they take as long as a wrong secret.
func (a *authServer) dummyHash() string {
	a.dummyOnce.Do(func() { a.dummy, _ = account.Hash("not-a-secret", a.iterations) })
	return a.dummy
}

func (a *authServer) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Phone, PIN string }
	if !decode(w, r, &in) {
		return
	}
	phone, _ := account.NormalizePhone(in.Phone) // "" for text that is not a number
	who, ok := a.signIn(w, r, senderKind, phone, in.PIN)
	if ok {
		writeJSON(w, http.StatusOK, senderView{Name: who.name, Phone: who.key})
	}
}

// attempt is the outcome of checking a secret.
type attempt int

const (
	attemptOK attempt = iota
	attemptWrong
	attemptLocked
)

// checkSecret checks the secret of the account with this key, and counts wrong attempts with tiered
// locks. Sign-in and the PIN at send share the count, so a PIN cannot be guessed on another screen.
// On success onOK runs inside the transaction that holds the account row. An empty key means input
// that can never match, which is answered like a wrong secret.
func (a *authServer) checkSecret(ctx context.Context, k accountKind, key, secret string, onOK func(tx pgx.Tx, id int64) error) (accountRef, attempt, time.Time, error) {
	if key == "" {
		account.Verify(a.dummyHash(), secret)
		return accountRef{}, attemptWrong, time.Time{}, nil
	}

	// Step 1, no lock held: find the account and check the secret. PBKDF2 is slow, so it never runs
	// while a database connection waits on a row lock.
	var who accountRef
	var hash string
	var lockedUntil *time.Time
	q := fmt.Sprintf("SELECT id, %s, locked_until FROM %s WHERE %s = $1", k.secret, k.accounts, k.key)
	err := a.db.QueryRow(ctx, q, key).Scan(&who.id, &hash, &lockedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		account.Verify(a.dummyHash(), secret)
		return accountRef{}, attemptWrong, time.Time{}, nil
	}
	if err != nil {
		return accountRef{}, 0, time.Time{}, err
	}
	if lockedUntil != nil && a.now().Before(*lockedUntil) {
		return accountRef{}, attemptLocked, *lockedUntil, nil
	}
	ok, err := account.Verify(hash, secret)
	if err != nil {
		return accountRef{}, 0, time.Time{}, fmt.Errorf("verify secret: %w", err)
	}

	var (
		result attempt
		until  time.Time
	)
	// Step 2: count the attempt under the row lock, so concurrent wrong attempts count one by one.
	err = pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		var failed, level int
		q := fmt.Sprintf(`SELECT name, %s, failed_attempts, lock_level, locked_until FROM %s WHERE id = $1 FOR UPDATE`,
			k.key, k.accounts)
		if err := tx.QueryRow(ctx, q, who.id).Scan(&who.name, &who.key, &failed, &level, &lockedUntil); err != nil {
			return err
		}
		now := a.now()
		if lockedUntil != nil {
			// Another attempt may have locked the account since step 1.
			if now.Before(*lockedUntil) {
				result, until = attemptLocked, *lockedUntil
				return nil
			}
			// The lock is over: a fresh count, but the tier stays.
			failed, lockedUntil = 0, nil
		}
		if ok {
			result = attemptOK
			q := fmt.Sprintf("UPDATE %s SET failed_attempts = 0, lock_level = 0, locked_until = NULL WHERE id = $1", k.accounts)
			if _, err := tx.Exec(ctx, q, who.id); err != nil {
				return err
			}
			if onOK == nil {
				return nil
			}
			return onOK(tx, who.id)
		}
		failed++
		result = attemptWrong
		if failed >= maxFailedAttempts {
			until = now.Add(lockFor(level))
			lockedUntil, failed, level, result = &until, 0, level+1, attemptLocked
		}
		q = fmt.Sprintf("UPDATE %s SET failed_attempts = $2, lock_level = $3, locked_until = $4 WHERE id = $1", k.accounts)
		_, err := tx.Exec(ctx, q, who.id, failed, level, lockedUntil)
		return err
	})
	if err != nil {
		return accountRef{}, 0, time.Time{}, err
	}
	if result != attemptOK {
		return accountRef{}, result, until, nil
	}
	return who, result, until, nil
}

// lockedReply answers 423 with the time the lock ends.
func lockedReply(w http.ResponseWriter, until time.Time) {
	writeJSON(w, http.StatusLocked, map[string]string{"error": "locked", "locked_until": until.Format(time.RFC3339)})
}

// signIn checks the secret and opens a session. It answers every failure itself; on success it
// sets the cookie and the caller writes the body.
func (a *authServer) signIn(w http.ResponseWriter, r *http.Request, k accountKind, key, secret string) (accountRef, bool) {
	// Counted before the secret is hashed, so one address cannot spray PINs or load the CPU.
	if !a.allow(w, r, k.limit) {
		return accountRef{}, false
	}
	var token string
	who, result, until, err := a.checkSecret(r.Context(), k, key, secret, func(tx pgx.Tx, id int64) error {
		var err error
		token, err = a.newSession(r.Context(), tx, k, id)
		return err
	})
	switch {
	case err != nil:
		serverError(w, "login", err)
	case result == attemptLocked:
		lockedReply(w, until)
	case result == attemptWrong:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong_credentials"})
	default:
		a.setCookie(w, r, k, token)
		return who, true
	}
	return accountRef{}, false
}

type senderView struct {
	Role  string `json:"role,omitempty"`
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

func (a *authServer) signup(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Phone, PIN string }
	if !decode(w, r, &in) {
		return
	}
	fields := map[string]string{}
	name, code := account.NormalizeName(in.Name)
	if code != "" {
		fields["name"] = code
	}
	phone, code := account.NormalizePhone(in.Phone)
	if code != "" {
		fields["phone"] = code
	}
	if code := account.CheckPIN(in.PIN); code != "" {
		fields["pin"] = code
	}
	if len(fields) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "fields": fields})
		return
	}
	if !a.allow(w, r, signupLimit) {
		return
	}
	hash, err := account.Hash(in.PIN, a.iterations)
	if err != nil {
		serverError(w, "hash pin", err)
		return
	}

	var token string
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(r.Context(), `INSERT INTO senders (name, phone, pin_hash) VALUES ($1, $2, $3)
			ON CONFLICT (phone) DO NOTHING RETURNING id`, name, phone, hash).Scan(&id)
		if err != nil {
			return err
		}
		// Every Pengirim has an MYR wallet from the first moment, opened in the same transaction.
		if _, err := ledger.OpenWallet(r.Context(), tx, id); err != nil {
			return err
		}
		token, err = a.newSession(r.Context(), tx, senderKind, id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "phone_taken"})
		return
	}
	if err != nil {
		serverError(w, "signup", err)
		return
	}
	a.setCookie(w, r, senderKind, token)
	writeJSON(w, http.StatusCreated, senderView{Name: name, Phone: phone})
}

// me returns which Pengirim is signed in, and moves the session end 7 days ahead.
func (a *authServer) me(w http.ResponseWriter, r *http.Request) {
	if who, ok := a.session(w, r, senderKind); ok {
		writeJSON(w, http.StatusOK, senderView{Role: "sender", Name: who.name, Phone: who.key})
	}
}

// wallet returns the signed-in Pengirim's own wallet; there is no id to swap.
// The balance is an integer in sen, the screen turns it into RM.
func (a *authServer) wallet(w http.ResponseWriter, r *http.Request) {
	who, ok := a.session(w, r, senderKind)
	if !ok {
		return
	}
	_, balance, err := ledger.Wallet(r.Context(), a.db, who.id)
	if err != nil {
		serverError(w, "wallet", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"currency": "MYR", "scale": 2, "balance": balance})
}

// session finds the account behind this browser's cookie of kind k and moves the session end
// k.idle ahead. It answers 401 or 500 itself when there is no live session.
func (a *authServer) session(w http.ResponseWriter, r *http.Request, k accountKind) (accountRef, bool) {
	c, err := r.Cookie(k.cookie)
	if err != nil {
		unauthorized(w)
		return accountRef{}, false
	}
	hash := hashToken(c.Value)
	now := a.now()
	var who accountRef
	var expires time.Time
	q := fmt.Sprintf(`SELECT a.id, a.name, a.%s, x.expires_at FROM %s x JOIN %s a ON a.id = x.%s WHERE x.token_hash = $1`,
		k.key, k.sessions, k.accounts, k.owner)
	err = a.db.QueryRow(r.Context(), q, hash).Scan(&who.id, &who.name, &who.key, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		unauthorized(w)
		return accountRef{}, false
	}
	if err != nil {
		serverError(w, "session", err)
		return accountRef{}, false
	}
	if !now.Before(expires) {
		a.db.Exec(r.Context(), fmt.Sprintf("DELETE FROM %s WHERE token_hash = $1", k.sessions), hash)
		unauthorized(w)
		return accountRef{}, false
	}
	q = fmt.Sprintf("UPDATE %s SET expires_at = $2 WHERE token_hash = $1", k.sessions)
	if _, err := a.db.Exec(r.Context(), q, hash, now.Add(k.idle)); err != nil {
		serverError(w, "extend session", err)
		return accountRef{}, false
	}
	a.setCookie(w, r, k, c.Value)
	return who, true
}

// newSession stores the SHA-256 of a random token; only the browser holds the token itself.
func (a *authServer) newSession(ctx context.Context, tx pgx.Tx, k accountKind, id int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	q := fmt.Sprintf("INSERT INTO %s (token_hash, %s, expires_at) VALUES ($1, $2, $3)", k.sessions, k.owner)
	_, err := tx.Exec(ctx, q, hashToken(token), id, a.now().Add(k.idle))
	return token, err
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (a *authServer) setCookie(w http.ResponseWriter, r *http.Request, k accountKind, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     k.cookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(k.idle / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

// isHTTPS trusts X-Forwarded-Proto because only our own proxy sits in front of the API.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// jsonOnly refuses other content types, so a plain HTML form on another site cannot post here.
func jsonOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "json_required"})
			return
		}
		next(w, r)
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_json"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func unauthorized(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
}

// serverError logs the cause and gives the user no internals.
func serverError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
}
