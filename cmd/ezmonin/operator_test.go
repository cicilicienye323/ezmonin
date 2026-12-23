package main

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const nurulEmail = "nurul.aisyah@ezmonin.test"

var passwordLine = regexp.MustCompile(`(?m)^Password \(shown once\): (\S+)$`)

// runCreate runs the create-operator command and returns its output.
func runCreate(t *testing.T, db *pgxpool.Pool, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := createOperator(context.Background(), db, 1000, args, &out)
	return out.String(), err
}

func createNurul(t *testing.T, db *pgxpool.Pool) string {
	t.Helper()
	out, err := runCreate(t, db, "-email", "Nurul.Aisyah@EZMonin.test", "-name", "Nurul Aisyah binti Mohd Kamarulzaman")
	if err != nil {
		t.Fatalf("create-operator: %v", err)
	}
	m := passwordLine.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no password line in output %q", out)
	}
	return m[1]
}

func countOperators(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM operators").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateOperatorPrintsPasswordOnce(t *testing.T) {
	db := testDB(t)
	out, err := runCreate(t, db, "-email", "  Nurul.Aisyah@EZMonin.test ", "-name", "Nurul Aisyah binti Mohd Kamarulzaman")
	if err != nil {
		t.Fatalf("create-operator: %v", err)
	}
	if !strings.Contains(out, nurulEmail) {
		t.Fatalf("output %q does not name the tidied email", out)
	}
	matches := passwordLine.FindAllStringSubmatch(out, -1)
	if len(matches) != 1 {
		t.Fatalf("want exactly one password line, output %q", out)
	}
	password := matches[0][1]
	if !regexp.MustCompile(`^[A-HJ-NP-Za-km-z2-9]{16}$`).MatchString(password) {
		t.Fatalf("password %q is not 16 characters from the unambiguous alphabet", password)
	}

	var email, name, stored string
	db.QueryRow(context.Background(), "SELECT email, name, password_hash FROM operators").Scan(&email, &name, &stored)
	if email != nurulEmail || name != "Nurul Aisyah binti Mohd Kamarulzaman" {
		t.Fatalf("stored %q %q", email, name)
	}
	if strings.Contains(stored, password) || !strings.HasPrefix(stored, "pbkdf2-sha256$") {
		t.Fatalf("stored password %q is not a pbkdf2 hash", stored)
	}

	// Two runs never print the same password.
	out2, err := runCreate(t, db, "-email", "hafiz@ezmonin.test", "-name", "Hafiz Rahman")
	if err != nil {
		t.Fatal(err)
	}
	if passwordLine.FindStringSubmatch(out2)[1] == password {
		t.Fatal("two operators got the same password")
	}
}

func TestCreateOperatorRefusesBadInput(t *testing.T) {
	db := testDB(t)
	createNurul(t, db)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"not an email", []string{"-email", "nurul", "-name", "Nurul Aisyah"}, "email must look like name@domain"},
		{"display name", []string{"-email", "Nurul <x@ezmonin.test>", "-name", "Nurul Aisyah"}, "email must look like name@domain"},
		{"short name", []string{"-email", "x@ezmonin.test", "-name", "N"}, "name must be 2 to 60 letters"},
		{"no email", []string{"-name", "Nurul Aisyah"}, "-email is required"},
		{"same email", []string{"-email", "NURUL.AISYAH@ezmonin.test", "-name", "Nurul Lain"}, "an operator with this email already exists"},
		{"unknown flag", []string{"-email", "x@ezmonin.test", "-name", "Nurul Aisyah", "-password", "x"}, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runCreate(t, db, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if passwordLine.MatchString(out) {
				t.Fatalf("a refused run printed a password: %q", out)
			}
			if n := countOperators(t, db); n != 1 {
				t.Fatalf("%d operators, want 1", n)
			}
		})
	}
}

// startOperatorAPI starts the API with one Operator, Nurul, and returns her password.
func startOperatorAPI(t *testing.T, now func() time.Time) (*apiClient, *pgxpool.Pool, string) {
	t.Helper()
	c, db := startAuthAPI(t, now)
	return c, db, createNurul(t, db)
}

func operatorLogin(email, password string) map[string]string {
	return map[string]string{"email": email, "password": password}
}

func TestOperatorSignsIn(t *testing.T) {
	c, _, password := startOperatorAPI(t, time.Now)

	r := c.do("POST", "/api/operator/login", operatorLogin("NURUL.Aisyah@ezmonin.test", password))
	if r.status != http.StatusOK || r.body["email"] != nurulEmail {
		t.Fatalf("login: %d %v", r.status, r.body)
	}
	cookie := r.header.Get("Set-Cookie")
	if !strings.HasPrefix(cookie, "ezmonin_operator=") || !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
		t.Fatalf("operator cookie %q", cookie)
	}
	me := c.do("GET", "/api/operator/me", nil)
	if me.status != http.StatusOK || me.body["role"] != "operator" || me.body["name"] != "Nurul Aisyah binti Mohd Kamarulzaman" || me.body["email"] != nurulEmail {
		t.Fatalf("me: %d %v", me.status, me.body)
	}
}

func TestOperatorLoginFailureLooksTheSame(t *testing.T) {
	c, _, password := startOperatorAPI(t, time.Now)
	for name, body := range map[string]map[string]string{
		"wrong password": operatorLogin(nurulEmail, password+"x"),
		"unknown email":  operatorLogin("hafiz@ezmonin.test", password),
		"not an email":   operatorLogin("nurul", password),
		"short password": operatorLogin(nurulEmail, "short"),
	} {
		r := c.do("POST", "/api/operator/login", body)
		if r.status != http.StatusUnauthorized || r.body["error"] != "wrong_credentials" || r.header.Get("Set-Cookie") != "" {
			t.Fatalf("%s: %d %v cookie %q", name, r.status, r.body, r.header.Get("Set-Cookie"))
		}
	}
}

func TestOperatorLocksInTiers(t *testing.T) {
	clk := frozenClock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	c, _, password := startOperatorAPI(t, clk.Now)
	wrongFive := func() apiReply {
		var r apiReply
		for i := 0; i < 5; i++ {
			r = c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, "wrong-password-1"))
		}
		return r
	}

	r := wrongFive()
	if r.status != http.StatusLocked || r.body["locked_until"] != "2027-01-04T09:15:00Z" {
		t.Fatalf("first lock: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password)); r.status != http.StatusLocked {
		t.Fatalf("right password while locked: %d, want 423", r.status)
	}
	clk.Set(clk.Now().Add(15 * time.Minute))
	if r := wrongFive(); r.status != http.StatusLocked || r.body["locked_until"] != "2027-01-04T10:15:00Z" {
		t.Fatalf("second lock: %d %v", r.status, r.body)
	}
	clk.Set(clk.Now().Add(time.Hour))
	if r := c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password)); r.status != http.StatusOK {
		t.Fatalf("after second lock: %d %v", r.status, r.body)
	}
	// The success reset the tier, so the next 5 wrong lock for 15 minutes again.
	if r := wrongFive(); r.body["locked_until"] != "2027-01-04T10:30:00Z" {
		t.Fatalf("after reset: %d %v", r.status, r.body)
	}
}

func TestOperatorSignsOut(t *testing.T) {
	c, db, password := startOperatorAPI(t, time.Now)
	c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password))
	old := c.http.Jar.Cookies(mustURL(t, c.base))

	if r := c.do("POST", "/api/operator/logout", map[string]string{}); r.status != http.StatusNoContent {
		t.Fatalf("logout: %d", r.status)
	}
	var n int
	db.QueryRow(context.Background(), "SELECT count(*) FROM operator_sessions").Scan(&n)
	if n != 0 {
		t.Fatalf("%d operator sessions left", n)
	}
	// The old cookie, sent again by hand, no longer opens anything.
	replay := newClient(t, c.base)
	replay.http.Jar.SetCookies(mustURL(t, c.base), old)
	if r := replay.do("GET", "/api/operator/me", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("old cookie: %d", r.status)
	}
}

func TestOperatorSessionEndsAfterEightIdleHours(t *testing.T) {
	clk := frozenClock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	c, _, password := startOperatorAPI(t, clk.Now)
	c.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password))

	clk.Set(clk.Now().Add(7 * time.Hour))
	if r := c.do("GET", "/api/operator/me", nil); r.status != http.StatusOK {
		t.Fatalf("after 7 hours: %d", r.status)
	}
	clk.Set(clk.Now().Add(8*time.Hour + time.Minute))
	if r := c.do("GET", "/api/operator/me", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("8 hours 1 minute after the last call: %d, want 401", r.status)
	}
}

func TestSenderAndOperatorSessionsStayApart(t *testing.T) {
	siti, db := startAuthAPI(t, time.Now)
	password := createNurul(t, db)
	nurul := newClient(t, siti.base)

	siti.do("POST", "/api/signup", signup("Siti Rahayu", "12-345 6789", "482915"))
	nurul.do("POST", "/api/operator/login", operatorLogin(nurulEmail, password))

	if r := siti.do("GET", "/api/operator/me", nil); r.status != http.StatusUnauthorized || r.body["error"] != "unauthorized" {
		t.Fatalf("sender cookie on operator me: %d %v", r.status, r.body)
	}
	if r := nurul.do("GET", "/api/me", nil); r.status != http.StatusUnauthorized || r.body["error"] != "unauthorized" {
		t.Fatalf("operator cookie on sender me: %d %v", r.status, r.body)
	}
	// A sender token copied into the operator cookie still finds no operator session.
	for _, ck := range siti.http.Jar.Cookies(mustURL(t, siti.base)) {
		if ck.Name == sessionCookie {
			forged := newClient(t, siti.base)
			forged.http.Jar.SetCookies(mustURL(t, siti.base), []*http.Cookie{{Name: operatorCookie, Value: ck.Value}})
			if r := forged.do("GET", "/api/operator/me", nil); r.status != http.StatusUnauthorized {
				t.Fatalf("sender token as operator cookie: %d", r.status)
			}
		}
	}
}
