// Package recipient holds the input rules for recipients and the simulated bank name check.
//
// Xendit sells account name checks as a separate product (Xendit Data Services) that its test
// mode does not offer, so EZMonin checks names against the small directory below instead.
// It is a stand-in, written as one: no bank is asked.
package recipient

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Channels are Xendit payout channel codes, so payouts (EZM-9) can use them as they are.
const (
	BRI   = "ID_BRI"
	DANA  = "ID_DANA"
	GoPay = "ID_GOPAY"
)

// Error codes the API returns and the web translates.
const (
	ErrInvalidLabel   = "invalid_label"
	ErrInvalidChannel = "invalid_channel"
	ErrInvalidAccount = "invalid_account"
)

var (
	ErrNotFound    = errors.New("account not found")
	ErrUnavailable = errors.New("bank check unavailable")
)

// NormalizeLabel trims and collapses spaces. 1 to 30 characters, no control characters.
func NormalizeLabel(raw string) (string, string) {
	label := strings.Join(strings.Fields(raw), " ")
	if n := utf8.RuneCountInString(label); n < 1 || n > 30 {
		return "", ErrInvalidLabel
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return "", ErrInvalidLabel
		}
	}
	return label, ""
}

// NormalizeAccount checks a number for its channel and returns the digits only, or an error code:
// ErrInvalidChannel for an unknown channel, ErrInvalidAccount for a number that does not fit it.
// BRI: 13 to 17 digits, as Xendit documents. DANA and GoPay: an Indonesian mobile number,
// written 08… with 10 to 13 digits; +62 or 62 in front becomes 0. Spaces and hyphens are ignored.
func NormalizeAccount(channel, raw string) (string, string) {
	s := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(raw))
	switch channel {
	case BRI:
		if !digits(s) || len(s) < 13 || len(s) > 17 {
			return "", ErrInvalidAccount
		}
		return s, ""
	case DANA, GoPay:
		switch {
		case strings.HasPrefix(s, "+62"):
			s = "0" + s[3:]
		case strings.HasPrefix(s, "62"):
			s = "0" + s[2:]
		}
		if !digits(s) || !strings.HasPrefix(s, "08") || len(s) < 10 || len(s) > 13 {
			return "", ErrInvalidAccount
		}
		return s, ""
	}
	return "", ErrInvalidChannel
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// directory is the simulated bank data: the test recipients for local runs and tests.
var directory = map[string]string{
	BRI + ":002301000123308": "AMINAH",
	BRI + ":034101000743303": "SRI WAHYUNINGSIH BINTI SLAMET RIYADI",
	BRI + ":002301000777777": "DEWI LESTARI", // payouts to it fail in cmd/fakexendit
	BRI + ":002301000888888": "RINA KARTIKA", // payouts to it succeed, then are reversed in cmd/fakexendit
	DANA + ":081234567890":   "AMINAH",
	GoPay + ":085711223344":  "BUDI SANTOSO",
}

// unavailable is the one number that makes the simulated bank fail to answer.
const unavailable = BRI + ":002301000999999"

// Lookup returns the name the bank has for a normalized account.
func Lookup(channel, account string) (string, error) {
	key := channel + ":" + account
	if key == unavailable {
		return "", ErrUnavailable
	}
	name, ok := directory[key]
	if !ok {
		return "", ErrNotFound
	}
	return name, nil
}

// Matches says whether the typed name is the bank name, or its first words: case, spaces and
// punctuation do not count. "Aminah" matches AMINAH; "Amina" and a later word alone do not.
// A bank name of two or more words needs at least two, so one common first name ("Sri")
// cannot unlock a full name.
func Matches(typed, bank string) bool {
	t, b := words(typed), words(bank)
	if len(t) < min(2, len(b)) || len(t) == 0 || len(t) > len(b) {
		return false
	}
	for i := range t {
		if t[i] != b[i] {
			return false
		}
	}
	return true
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToUpper(s), func(r rune) bool { return !unicode.IsLetter(r) })
}
