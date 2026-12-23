// Package account holds the input rules and secret hashing for sign-up and sign-in.
package account

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Error codes the API returns and the web translates.
const (
	ErrInvalidName  = "invalid_name"
	ErrInvalidPhone = "invalid_phone"
	ErrInvalidPIN   = "invalid_pin"
	ErrWeakPIN      = "weak_pin"
)

// NormalizeName trims the name and collapses inner spaces.
// It returns ErrInvalidName for fewer than 2 or more than 60 characters, digits, or control characters.
func NormalizeName(raw string) (string, string) {
	name := strings.Join(strings.Fields(raw), " ")
	n := utf8.RuneCountInString(name)
	if n < 2 || n > 60 {
		return "", ErrInvalidName
	}
	for _, r := range name {
		if unicode.IsDigit(r) || unicode.IsControl(r) {
			return "", ErrInvalidName
		}
	}
	return name, ""
}

// NormalizePhone turns a Malaysian mobile number into +601XXXXXXXX(X).
// Spaces and hyphens are ignored; "+60", "60" or "0" in front are accepted.
func NormalizePhone(raw string) (string, string) {
	s := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(s, "+60"):
		s = s[3:]
	case strings.HasPrefix(s, "60"):
		s = s[2:]
	case strings.HasPrefix(s, "0"):
		s = s[1:]
	}
	// National mobile numbers are 1 followed by 8 or 9 digits.
	if len(s) < 9 || len(s) > 10 || s[0] != '1' {
		return "", ErrInvalidPhone
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", ErrInvalidPhone
		}
	}
	return "+60" + s, ""
}

// CheckPIN returns ErrInvalidPIN unless the PIN is exactly 6 digits,
// and ErrWeakPIN for 6 equal digits or a run going up or down by one.
func CheckPIN(pin string) string {
	if len(pin) != 6 {
		return ErrInvalidPIN
	}
	for i := 0; i < len(pin); i++ {
		if pin[i] < '0' || pin[i] > '9' {
			return ErrInvalidPIN
		}
	}
	same, up, down := true, true, true
	for i := 1; i < len(pin); i++ {
		d := int(pin[i]) - int(pin[i-1])
		same = same && d == 0
		up = up && d == 1
		down = down && d == -1
	}
	if same || up || down {
		return ErrWeakPIN
	}
	return ""
}

// Production cost of PBKDF2-SHA256, the 2023 OWASP figure.
const DefaultIterations = 600_000

// Hash returns "pbkdf2-sha256$<iterations>$<salt>$<key>" with a random 16 byte salt.
func Hash(secret string, iterations int) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, secret, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// Verify reports whether secret matches a value made by Hash, in constant time.
// The iteration count comes from the stored value, so old hashes keep working when the default changes.
func Verify(stored, secret string) (bool, error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false, errors.New("unknown hash format")
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 {
		return false, errors.New("bad iteration count")
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return false, err
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil {
		return false, err
	}
	got, err := pbkdf2.Key(sha256.New, secret, salt, iterations, len(want))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
