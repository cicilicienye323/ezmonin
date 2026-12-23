package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ezmonin/internal/account"
)

const (
	sessionCookie = "ezmonin_session"
	senderIdle    = 7 * 24 * time.Hour // a Pengirim session ends after 7 days without a request
	maxBodyBytes  = 4 << 10
)

// authServer signs Pengirim up and in, and keeps their sessions.
type authServer struct {
	db         *pgxpool.Pool
	now        func() time.Time
	iterations int // PBKDF2 cost; tests lower it

	dummyOnce sync.Once
	dummy     string
}

func (a *authServer) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/signup", jsonOnly(a.signup))
	mux.HandleFunc("POST /api/login", jsonOnly(a.login))
	mux.HandleFunc("POST /api/logout", jsonOnly(a.logout))
	mux.HandleFunc("GET /api/me", a.me)
}

// logout deletes this browser's session and clears the cookie. Without a session it still answers 204.
func (a *authServer) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, err := a.db.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash = $1", hashToken(c.Value)); err != nil {
			serverError(w, "logout", err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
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

// dummyHash is verified for unknown numbers, so they take as long as a wrong PIN.
func (a *authServer) dummyHash() string {
	a.dummyOnce.Do(func() { a.dummy, _ = account.Hash("not-a-pin", a.iterations) })
	return a.dummy
}

func (a *authServer) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Phone, PIN string }
	if !decode(w, r, &in) {
		return
	}
	wrong := func() { writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong_credentials"}) }
	phone, code := account.NormalizePhone(in.Phone)
	if code != "" {
		account.Verify(a.dummyHash(), in.PIN)
		wrong()
		return
	}

	type outcome int
	const (
		signedIn outcome = iota
		badPIN
		locked
	)
	var (
		result outcome
		until  time.Time
		view   senderView
		token  string
	)
	// Step 1, no lock held: find the account and check the PIN. PBKDF2 is slow, so it never runs
	// while a database connection waits on a row lock.
	var id int64
	var hash string
	var lockedUntil *time.Time
	err := a.db.QueryRow(r.Context(), "SELECT id, pin_hash, locked_until FROM senders WHERE phone = $1", phone).
		Scan(&id, &hash, &lockedUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		account.Verify(a.dummyHash(), in.PIN)
		wrong()
		return
	}
	if err != nil {
		serverError(w, "login", err)
		return
	}
	if lockedUntil != nil && a.now().Before(*lockedUntil) {
		writeJSON(w, http.StatusLocked, map[string]string{"error": "locked", "locked_until": lockedUntil.Format(time.RFC3339)})
		return
	}
	ok, err := account.Verify(hash, in.PIN)
	if err != nil {
		serverError(w, "verify pin", err)
		return
	}

	// Step 2: count the attempt under the row lock, so concurrent wrong attempts count one by one.
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var failed, level int
		err := tx.QueryRow(r.Context(), `SELECT name, phone, failed_attempts, lock_level, locked_until
			FROM senders WHERE id = $1 FOR UPDATE`, id).
			Scan(&view.Name, &view.Phone, &failed, &level, &lockedUntil)
		if err != nil {
			return err
		}
		now := a.now()
		if lockedUntil != nil {
			// Another attempt may have locked the account since step 1.
			if now.Before(*lockedUntil) {
				result, until = locked, *lockedUntil
				return nil
			}
			// The lock is over: a fresh count, but the tier stays.
			failed, lockedUntil = 0, nil
		}
		if ok {
			result = signedIn
			if _, err := tx.Exec(r.Context(), `UPDATE senders SET failed_attempts = 0, lock_level = 0, locked_until = NULL
				WHERE id = $1`, id); err != nil {
				return err
			}
			token, err = a.newSession(r.Context(), tx, id)
			return err
		}
		failed++
		result = badPIN
		if failed >= maxFailedAttempts {
			until = now.Add(lockFor(level))
			lockedUntil, failed, level, result = &until, 0, level+1, locked
		}
		_, err = tx.Exec(r.Context(), `UPDATE senders SET failed_attempts = $2, lock_level = $3, locked_until = $4
			WHERE id = $1`, id, failed, level, lockedUntil)
		return err
	})
	if err != nil {
		serverError(w, "login", err)
		return
	}
	switch result {
	case signedIn:
		a.setCookie(w, r, token)
		writeJSON(w, http.StatusOK, view)
	case locked:
		writeJSON(w, http.StatusLocked, map[string]string{"error": "locked", "locked_until": until.Format(time.RFC3339)})
	default:
		wrong()
	}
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
		token, err = a.newSession(r.Context(), tx, id)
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
	a.setCookie(w, r, token)
	writeJSON(w, http.StatusCreated, senderView{Name: name, Phone: phone})
}

// me returns who is signed in, and moves the session end 7 days ahead.
func (a *authServer) me(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		unauthorized(w)
		return
	}
	hash := hashToken(c.Value)
	now := a.now()
	var v senderView
	var expires time.Time
	err = a.db.QueryRow(r.Context(), `SELECT s.name, s.phone, x.expires_at FROM sessions x
		JOIN senders s ON s.id = x.sender_id WHERE x.token_hash = $1`, hash).Scan(&v.Name, &v.Phone, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		unauthorized(w)
		return
	}
	if err != nil {
		serverError(w, "me", err)
		return
	}
	if !now.Before(expires) {
		a.db.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash = $1", hash)
		unauthorized(w)
		return
	}
	if _, err := a.db.Exec(r.Context(), "UPDATE sessions SET expires_at = $2 WHERE token_hash = $1", hash, now.Add(senderIdle)); err != nil {
		serverError(w, "extend session", err)
		return
	}
	a.setCookie(w, r, c.Value)
	v.Role = "sender"
	writeJSON(w, http.StatusOK, v)
}

// newSession stores the SHA-256 of a random token; only the browser holds the token itself.
func (a *authServer) newSession(ctx context.Context, tx pgx.Tx, senderID int64) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	_, err := tx.Exec(ctx, "INSERT INTO sessions (token_hash, sender_id, expires_at) VALUES ($1, $2, $3)",
		hashToken(token), senderID, a.now().Add(senderIdle))
	return token, err
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func (a *authServer) setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(senderIdle / time.Second),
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
