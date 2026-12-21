package authenticator

import (
	"encoding/base32"
	"errors"
	"strings"
	"testing"
)

type outcome struct {
	err   string
	calls []Ask
	said  []string
}

func runIt(t *testing.T, answer string, codes func(key string) string, first string) outcome {
	t.Helper()
	var o outcome
	call := func(a Ask) (string, error) {
		o.calls = append(o.calls, a)
		if a.Secret != "" {
			return "saved", nil // what the pod answers once the key is stored
		}
		return first, nil
	}
	ask := func(prompt string) (string, error) {
		if strings.HasPrefix(prompt, "Add") {
			return answer, nil
		}
		return codes(shownKey(o.said)), nil
	}
	err := SetUp(
		"A@B.C",
		call,
		IO{Ask: ask, Say: func(s string) { o.said = append(o.said, s) }, Now: func() float64 { return 1000 }},
	)
	if err != nil {
		var r *RefusedError
		if !errors.As(err, &r) {
			t.Fatalf("not a refusal: %v", err)
		}
		o.err = r.Msg
	}
	return o
}

func shownKey(said []string) string {
	for _, s := range said {
		if strings.HasPrefix(s, "    ") {
			return strings.ReplaceAll(s, " ", "")
		}
	}
	return ""
}

func code(t *testing.T, key string, when float64) string {
	t.Helper()
	c, err := CodeAt(key, when)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCodesMatchRFC6238(t *testing.T) {
	key := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	for when, want := range map[float64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if got := code(t, key, when); got != want {
			t.Errorf("at %v: %s, want %s", when, got, want)
		}
	}
}

func TestTheRightCodeSavesTheKeyShown(t *testing.T) {
	o := runIt(t, "y", func(key string) string { return code(t, key, 1000) }, "ok")
	if o.err != "" {
		t.Fatal(o.err)
	}
	if o.calls[1].Secret != shownKey(o.said) {
		t.Errorf("saved %q, showed %q", o.calls[1].Secret, shownKey(o.said))
	}
}

func TestWrongCodesSaveNothing(t *testing.T) {
	o := runIt(t, "y", func(key string) string { return code(t, key, 999000) }, "ok")
	if !strings.Contains(o.err, "Five wrong codes") || len(o.calls) != 1 {
		t.Errorf("%q after %d calls", o.err, len(o.calls))
	}
}

func TestANoSavesNothing(t *testing.T) {
	o := runIt(t, "", nil, "ok")
	if len(o.calls) != 1 || o.err != "Nothing changed." {
		t.Errorf("%q after %d calls", o.err, len(o.calls))
	}
}

func TestAccountsThatCannotHaveOneAreRefusedBeforeAKeyIsShown(t *testing.T) {
	for answer, message := range Refusals {
		o := runIt(t, "y", nil, answer)
		if len(o.calls) != 1 || len(o.said) != 0 || o.err != message {
			t.Errorf("%s: %q after %d calls, said %q", answer, o.err, len(o.calls), o.said)
		}
	}
}

// The link carries the e-mail as urllib's quote() wrote it, and the key as quote_plus() did.
func TestTheLinkIsWhatItWas(t *testing.T) {
	want := "otpauth://totp/Forever%3AA%40B.C?secret=ABC234&issuer=Forever&algorithm=SHA1&digits=6&period=30"
	if got := URI("ABC234", "A@B.C"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The website's pod runs the Go website, whose image has no shell and no Python: the question goes to its own
// `forever-web authenticator`, on PATH, in the web container of deploy/web.
func TestTheWebsitesPodIsAskedThroughForeverWeb(t *testing.T) {
	got := strings.Join(remoteArgs("ctx", "ns"), " ")
	if want := "--context ctx -n ns exec -i deploy/web -c web -- forever-web authenticator"; got != want {
		t.Errorf("kubectl %s", got)
	}
}
