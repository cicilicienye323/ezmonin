package db

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AppRole is the database role the API serves requests as. Migration 011 makes it; it owns no table.
const AppRole = "ezmonin_app"

// appRoleLock serializes password changes, so parallel starts and tests never update the role at once.
const appRoleLock = 7_401_020

// AppConfig sets the password of AppRole and returns ownerCfg changed to sign in as AppRole.
// The password is derived from the owner's, so it is the same at every start and needs no setting
// of its own; whoever knows the owner's password has every privilege already.
// limit: ALTER ROLE needs a superuser or a CREATEROLE owner. A managed database without either
// needs the role and its password made by hand, and this call removed.
func AppConfig(ctx context.Context, owner *pgxpool.Pool, ownerCfg *pgxpool.Config) (*pgxpool.Config, error) {
	if ownerCfg.ConnConfig.Password == "" {
		return nil, errors.New("DATABASE_URL needs a password: the API role's password is derived from it")
	}
	mac := hmac.New(sha256.New, []byte(ownerCfg.ConnConfig.Password))
	mac.Write([]byte(AppRole))
	password := hex.EncodeToString(mac.Sum(nil))

	err := pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", appRoleLock); err != nil {
			return err
		}
		verifier, err := scramVerifier(password)
		if err != nil {
			return err
		}
		// ALTER ROLE takes no parameters, so PostgreSQL quotes the name and verifier itself. Only the
		// SCRAM verifier is sent, so a server log of the statement does not show the password.
		var stmt string
		if err := tx.QueryRow(ctx, "SELECT format('ALTER ROLE %I WITH LOGIN PASSWORD %L', $1::text, $2::text)",
			AppRole, verifier).Scan(&stmt); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, stmt)
		return err
	})
	if err != nil {
		return nil, err
	}
	cfg := ownerCfg.Copy()
	cfg.ConnConfig.User = AppRole
	cfg.ConnConfig.Password = password
	return cfg, nil
}

// scramVerifier is what PostgreSQL stores for a SCRAM-SHA-256 password (RFC 5802 and 7677), in its
// own text form. PostgreSQL accepts it in ALTER ROLE as an already hashed password.
func scramVerifier(password string) (string, error) {
	const iterations = 4096 // PostgreSQL's scram_iterations default
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	keyed := func(name string) []byte {
		mac := hmac.New(sha256.New, salted)
		mac.Write([]byte(name))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(keyed("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(stored[:]), b64(keyed("Server Key"))), nil
}
