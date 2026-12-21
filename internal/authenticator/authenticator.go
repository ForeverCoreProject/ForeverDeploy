// Package authenticator sets up an authenticator on an administrator's account, which the admin page (k8s/admin)
// requires.
//
// It needs access to the cluster, so a password alone can never add one. It prints a key for an authenticator app,
// asks for the app's code, and only then saves the key. It refuses an account that is not an administrator on all
// realms, and one that already has an authenticator. The key goes to the database through the website's pod on
// stdin: it is in no Kubernetes object, no command line and no log.
//
// An account with an authenticator cannot sign in to the launcher: use an account kept for administration.
package authenticator

import (
	"bytes"
	stdctx "context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 with SHA-1 is what bnetserver checks
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"math"
	"os/exec"
	"strings"

	"github.com/blairham/ForeverDeploy/internal/value"
)

// Step is a code's lifetime in seconds.
const Step = 30

// Remote runs in the website's pod, the one program there that can reach the login database with its settings: the
// website's own (a Python app), so it is written in the website's language and run by its interpreter. It reads
// {"email", "secret"} on stdin; with no secret it only checks.
const Remote = `
import json, sys
from app import main
ask = json.load(sys.stdin)
with main.db() as conn, conn.cursor() as cur:
    cur.execute("SELECT b.id, COALESCE(b.authenticator_secret, '') <> '', COALESCE(MAX(aa.SecurityLevel), 0) "
                "FROM auth.battlenet_accounts b LEFT JOIN auth.account a ON a.battlenet_account = b.id "
                "LEFT JOIN auth.account_access aa ON aa.AccountID = a.id AND aa.RealmID = -1 "
                "WHERE b.email = %s GROUP BY b.id, b.authenticator_secret", (ask["email"],))
    row = cur.fetchone()
    answer = "missing" if not row else "has-one" if row[1] else "not-admin" if int(row[2]) < 3 else "ok"
    if answer == "ok" and ask.get("secret"):
        saved = cur.execute("UPDATE auth.battlenet_accounts SET authenticator_secret = %s "
                            "WHERE id = %s AND (authenticator_secret IS NULL OR authenticator_secret = '')", (ask["secret"], row[0]))
        conn.commit()
        answer = "saved" if saved == 1 else "has-one"
print("RESULT " + answer)
`

// Refusals are what the website's pod answers for an account that cannot have one.
var Refusals = map[string]string{
	"missing":   "No account has that e-mail.",
	"has-one":   "That account already has an authenticator.",
	"not-admin": "That account is not an administrator on all realms (security level 3, RealmID -1).",
}

// RefusedError is what it refuses, in one sentence.
type RefusedError struct{ Msg string }

func (r *RefusedError) Error() string { return r.Msg }

func refusal(answer string) error {
	if msg, ok := Refusals[answer]; ok {
		return &RefusedError{msg}
	}
	return &RefusedError{answer}
}

// NewSecret is a new key: 20 random bytes in base32.
func NewSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.EncodeToString(b), nil
}

// CodeAt is RFC 6238: six digits, 30 seconds, SHA-1, as bnetserver checks it.
func CodeAt(secret string, timestamp float64) (string, error) {
	key, err := base32.StdEncoding.DecodeString(secret)
	if err != nil {
		return "", err
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(int64(math.Floor(timestamp/Step)))) //nolint:gosec // a time step
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 0x0F
	n := binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7FFFFFFF
	return fmt.Sprintf("%06d", n%1000000), nil
}

// RightCode says whether code is the app's code at now, or one step either side.
func RightCode(secret, code string, now float64) bool {
	var digits strings.Builder
	for _, c := range code {
		if c >= '0' && c <= '9' {
			digits.WriteRune(c)
		}
	}
	if digits.Len() != 6 {
		return false
	}
	for _, d := range []float64{-1, 0, 1} {
		want, err := CodeAt(secret, now+d*Step)
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(digits.String())) == 1 {
			return true
		}
	}
	return false
}

// quote is urllib.parse.quote: everything but letters, digits, "_.-~" and "/" escaped.
func quote(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', strings.IndexByte("_.-~/", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// quotePlus is urllib.parse.quote_plus: quote with "/" escaped too, and spaces as "+".
func quotePlus(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(quote(s), "/", "%2F"), "%20", "+")
}

// URI is the otpauth link for the key.
func URI(secret, email string) string {
	query := []string{
		"secret=" + quotePlus(secret), "issuer=Forever", "algorithm=SHA1", "digits=6", fmt.Sprintf("period=%d", Step),
	}
	return "otpauth://totp/" + quote("Forever:"+email) + "?" + strings.Join(query, "&")
}

// Ask is a question to the website's pod: the e-mail, and the key when it is to be saved.
type Ask struct {
	Email  string
	Secret string
}

func (a Ask) json() string {
	m := value.NewMap("email", a.Email)
	if a.Secret != "" {
		m.Set("secret", a.Secret)
	}
	return value.JSON(m)
}

// RemoteCall asks the website's pod in namespace on context.
func RemoteCall(context, namespace string) func(Ask) (string, error) {
	return func(a Ask) (string, error) {
		cmd := exec.CommandContext(
			stdctx.Background(),
			"kubectl",
			"--context",
			context,
			"-n",
			namespace,
			"exec",
			"-i",
			"deploy/web",
			"-c",
			"web",
			"--",
			"python",
			"-c",
			Remote,
		)
		cmd.Stdin = strings.NewReader(a.json())
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		var results []string
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(line, "RESULT ") {
				results = append(results, strings.TrimSuffix(line[7:], "\r"))
			}
		}
		if err != nil || len(results) == 0 {
			lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
			last := lines[len(lines)-1]
			if last == "" {
				last = "no answer"
			}
			return "", &RefusedError{"The website's pod could not do it: " + last}
		}
		return results[len(results)-1], nil
	}
}

// IO is how SetUp talks to the person at the terminal.
type IO struct {
	// Ask shows a prompt and reads the answer.
	Ask func(prompt string) (string, error)
	// Say prints a line.
	Say func(line string)
	// Now is the time, in seconds.
	Now func() float64
}

// SetUp adds an authenticator to email's account: it checks the account, shows a new key, and saves it once the
// person has typed the code their app shows.
func SetUp(email string, call func(Ask) (string, error), io IO) error {
	answer, err := call(Ask{Email: email})
	if err != nil {
		return err
	}
	if answer != "ok" {
		return refusal(answer)
	}
	io.Say("An account with an authenticator cannot sign in to the launcher. Use an account kept for administration.")
	yes, err := io.Ask("Add an authenticator to " + email + "? [y/N] ")
	if err != nil {
		return err
	}
	if strings.ToLower(strings.TrimSpace(yes)) != "y" {
		return &RefusedError{"Nothing changed."}
	}
	secret, err := NewSecret()
	if err != nil {
		return err
	}
	groups := make([]string, 0, len(secret)/4+1)
	for i := 0; i < len(secret); i += 4 {
		groups = append(groups, secret[i:min(i+4, len(secret))])
	}
	io.Say("\nIn your authenticator app, add an account with this key (time-based, 6 digits):\n")
	io.Say("    " + strings.Join(groups, " "))
	io.Say("\nor as a link: " + URI(secret, email) + "\n")
	right := false
	for range 5 {
		code, askErr := io.Ask("The code the app shows: ")
		if askErr != nil {
			return askErr
		}
		if RightCode(secret, code, io.Now()) {
			right = true
			break
		}
		io.Say("That code is not right. Check the clock on your phone, then try the newest code.")
	}
	if !right {
		return &RefusedError{"Five wrong codes: nothing changed."}
	}
	answer, err = call(Ask{Email: email, Secret: secret})
	if err != nil {
		return err
	}
	if answer != "saved" {
		return refusal(answer)
	}
	io.Say(email + " now has an authenticator.")
	return nil
}
