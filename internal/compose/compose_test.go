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

// A site with its own names: every service, tag, profile and file is named from its realm list, the first realm by
// WORLD_PORT (not by name) is the one the others wait for, and nothing of this deployment's names is left.
func TestASiteOfItsOwn(t *testing.T) {
	list := t.TempDir()
	realm(t, list, "acme-live/main", "REALM_NAME=Main\nWORLD_PORT=9001\n")
	realm(t, list, "acme-live/hard", "REALM_NAME=Hard\nWORLD_PORT=9002\n")
	realm(t, list, "acme-beta/main", "REALM_NAME=Beta\nWORLD_PORT=9101\nWORLD_DB=world_beta\nHOTFIXES_DB=hotfixes_beta\n")
	realm(t, list, "acme-beta/pvp", "REALM_NAME=Beta PvP\nWORLD_PORT=9102\n")
	realm(t, list, "acme-beta/old", "ENABLED=0\n")
	realm(t, list, "acme-ltr/a", "REALM_NAME=Test\nWORLD_PORT=9201\nCLUSTER=local\n")
	out := t.TempDir()
	o := Options{Realms: list, Out: out, LiveGroup: "acme-live", PTRGroup: "acme-beta", LTRGroup: "acme-ltr"}
	made, err := Write(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(made) != 2 {
		t.Fatalf("made %d files", len(made))
	}
	text, _ := os.ReadFile(filepath.Join(out, Forever))
	forever := string(text)
	for _, want := range []string{
		"env_file: [../build/env/flavors_forever_flavor.env, ../build/env/realms_acme-live_main_realm.env]\n" +
			"    environment:\n      PUBLIC_ADDRESS: ${SITE_PUBLIC_ADDRESS:?set SITE_PUBLIC_ADDRESS in site.env}\n" +
			"    depends_on:\n      world-live-main: { condition: service_healthy }\n",
		"  world-live-hard:\n    extends:",
		"${LIVE_HARD_WORLDSERVER_TAG}",
		"  world-beta-main:\n    extends:",
		"world-live-main: { condition: service_healthy }   # the auth database's updates are live main's\n" +
			`    ports: ["9101:9101"]`,
		"  world-beta-pvp:\n    profiles: [beta-pvp]\n",
		"  bot-bridge-beta-pvp:\n    profiles: [beta-pvp]\n",
		"world-beta-main: { condition: service_healthy }\n" + `    ports: ["9102:9102"]`,
		"# --- acme-beta: its own world and hotfixes databases (world_beta, hotfixes_beta), administrators only",
		"overrides-beta-pvp: { file: ../build/realms/acme-beta/pvp/overrides/worldserver.conf }",
		"  bridge-beta-pvp:\n",
	} {
		if !strings.Contains(forever, want) {
			t.Errorf("forever.yml lacks %q", want)
		}
	}
	for _, unwanted := range []string{"wow-forever", "profiles: [live-", "beta-old", "acme-ltr", "  world-live-hard:\n    profiles"} {
		if strings.Contains(forever, unwanted) {
			t.Errorf("forever.yml has %q", unwanted)
		}
	}
	text, _ = os.ReadFile(filepath.Join(out, LTR))
	if ltr := string(text); !strings.Contains(ltr, "world-ltr-a:\n    extends:") || strings.Contains(ltr, "acme-beta") {
		t.Errorf("ltr.yml:\n%s", ltr)
	}

	// without an LTR group, its file goes
	o.LTRGroup = "none"
	if _, err := Write(o); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, LTR)); !os.IsNotExist(err) {
		t.Errorf("ltr.yml stayed: %v", err)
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
