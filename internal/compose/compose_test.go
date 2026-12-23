package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func realm(t *testing.T, list, path, env string) {
	t.Helper()
	dir := filepath.Join(list, path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "realm.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKeys(t *testing.T) {
	for live, want := range map[string]string{"wow-forever-live": "wow-forever-", "acme-live": "acme-", "live": "", "main": ""} {
		if got := Prefix(live); got != want {
			t.Errorf("Prefix(%s) = %q, want %q", live, got, want)
		}
	}
	if got := EnvKey(Key("acme-", "acme-beta", "pvp")); got != "BETA_PVP" {
		t.Errorf("EnvKey = %s", got)
	}
	if got := Key("", "main", "normal"); got != "main-normal" {
		t.Errorf("Key without a prefix = %s", got)
	}
}

func read(t *testing.T, out, piece string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(out, FileName(piece)))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func has(t *testing.T, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s lacks %q:\n%s", name, want, text)
		}
	}
}

func hasNot(t *testing.T, name, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s has %q", name, u)
		}
	}
}

// A site with its own names: every piece, service, tag, profile and file is named from its realm list, the first
// realm by WORLD_PORT (not by name) is the one the others wait for, and nothing of this deployment's names is left.
func TestASiteOfItsOwn(t *testing.T) {
	list := t.TempDir()
	realm(t, list, "acme-live/main", "REALM_NAME=Main\nWORLD_PORT=9001\n")
	realm(t, list, "acme-live/hard", "REALM_NAME=Hard\nWORLD_PORT=9002\n")
	realm(t, list, "acme-beta/main", "REALM_NAME=Beta\nWORLD_PORT=9101\nWORLD_DB=world_beta\nHOTFIXES_DB=hotfixes_beta\n")
	realm(t, list, "acme-beta/pvp", "REALM_NAME=Beta PvP\nWORLD_PORT=9102\n")
	realm(t, list, "acme-beta/old", "ENABLED=0\n")
	realm(t, list, "acme-ltr/a", "REALM_NAME=Test\nWORLD_PORT=9201\nCLUSTER=local\n")
	out := t.TempDir()
	// the files of before the pieces go when they are ours; one of someone else's stays
	if err := os.WriteFile(filepath.Join(out, "forever.yml"), []byte(Header+"old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "ltr.yml"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := Options{Realms: list, Out: out, LiveGroup: "acme-live", PTRGroup: "acme-beta", LTRGroup: "acme-ltr"}
	made, err := Write(o)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(made))
	for _, f := range made {
		names = append(names, filepath.Base(f.Path))
	}
	if got := strings.Join(
		names,
		" ",
	); got != "project-login.yml project-live.yml project-beta.yml project-ltr-login.yml project-ltr.yml" {
		t.Fatalf("made %s", got)
	}
	if _, err := os.Stat(filepath.Join(out, "forever.yml")); !os.IsNotExist(err) {
		t.Errorf("forever.yml stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "ltr.yml")); err != nil {
		t.Errorf("someone else's ltr.yml went: %v", err)
	}

	login := read(t, out, Login)
	has(t, "login", login,
		"env_file: [../build/env/flavors_forever_flavor.env, ../build/env/realms_acme-live_main_realm.env]\n"+
			"    environment:\n      PUBLIC_ADDRESS: ${SITE_PUBLIC_ADDRESS:?set SITE_PUBLIC_ADDRESS in site.env}\n"+
			"    depends_on:\n      wait-auth: { condition: service_completed_successfully }\n",
		"  # the auth database's updates are live main's: wait until it is listening, in its own project\n"+
			"  wait-auth:\n    extends: { file: templates.yml, service: wait-world }\n"+
			"    environment:\n      WORLD_HOST: world-live-main.${LIVE_NAMESPACE:?make kc-render writes LIVE_NAMESPACE}\n"+
			"      WORLD_PORT: \"9001\"\n",
		"acme-live (main, hard) and", "acme-beta (main, pvp), which are pieces",
		"networks:\n  forever: {}\n\nsecrets:\n  forever-certs:\n    external: true\n",
	)
	hasNot(t, "login", login, "world-live-hard:", "configs:", "acme-ltr")

	live := read(t, out, "live")
	has(t, "live", live,
		"  world-live-hard:\n    extends:",
		"${LIVE_HARD_WORLDSERVER_TAG}",
		"world-live-main: { condition: service_healthy }\n"+`    ports: ["9002:9002"]`,
		"overrides-live-main: { file: ../build/realms/acme-live/main/overrides/worldserver.conf }",
		"  bridge-live-hard:\n",
	)
	hasNot(t, "live", live, "wait-auth", "profiles:", "login:", "acme-beta")

	beta := read(t, out, "beta")
	has(t, "beta", beta,
		"  world-beta-main:\n    extends:",
		"    depends_on:\n      wait-auth: { condition: service_completed_successfully }\n"+`    ports: ["9101:9101"]`,
		"WORLD_HOST: world-live-main.${LIVE_NAMESPACE",
		"  world-beta-pvp:\n    profiles: [beta-pvp]\n",
		"  bot-bridge-beta-pvp:\n    profiles: [beta-pvp]\n",
		"world-beta-main: { condition: service_healthy }\n"+`    ports: ["9102:9102"]`,
		"hotfixes_beta); administrators only.",
		"overrides-beta-pvp: { file: ../build/realms/acme-beta/pvp/overrides/worldserver.conf }",
		"  bridge-beta-pvp:\n",
	)
	hasNot(t, "beta", beta, "beta-old", "  world-beta-main:\n    profiles")

	ltrLogin, ltr := read(t, out, LTRLogin), read(t, out, "ltr")
	has(t, "ltr-login", ltrLogin, "WORLD_HOST: world-ltr-a.${LTR_NAMESPACE", "realms_acme-ltr_a_realm.env")
	has(t, "ltr", ltr, "world-ltr-a:\n    extends:")
	hasNot(t, "ltr", ltr, "wait-auth", "acme-beta", "acme-live")

	for _, f := range made {
		hasNot(t, filepath.Base(f.Path), f.Text, "wow-forever", "profiles: [live-")
	}

	// without an LTR group, its pieces go
	o.LTRGroup = "none"
	if _, err := Write(o); err != nil {
		t.Fatal(err)
	}
	for _, piece := range []string{LTRLogin, "ltr"} {
		if _, err := os.Stat(filepath.Join(out, FileName(piece))); !os.IsNotExist(err) {
			t.Errorf("%s stayed: %v", FileName(piece), err)
		}
	}
}

// A group whose key is a piece's own name would overwrite that piece's file.
func TestGroupNamedLikeAPiece(t *testing.T) {
	list := t.TempDir()
	realm(t, list, "acme-live/main", "WORLD_PORT=1\n")
	realm(t, list, "acme-login/main", "WORLD_PORT=2\n")
	_, err := Files(Options{Realms: list, Out: t.TempDir(), LiveGroup: "acme-live", PTRGroup: "acme-login"})
	if err == nil || !strings.Contains(err.Error(), "piece") {
		t.Fatalf("err = %v", err)
	}
}

func TestNoLiveGroup(t *testing.T) {
	list := t.TempDir()
	realm(t, list, "acme-beta/main", "WORLD_PORT=1\n")
	_, err := Files(Options{Realms: list, Out: t.TempDir(), LiveGroup: "acme-live"})
	if err == nil || !strings.Contains(err.Error(), "SITE_LIVE_GROUP") {
		t.Fatalf("err = %v", err)
	}
}

func TestCommentsWrap(t *testing.T) {
	text := comment(strings.Repeat("word ", 60))
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if len(line) > 118 || !strings.HasPrefix(line, "# ") {
			t.Errorf("line %q", line)
		}
	}
}
