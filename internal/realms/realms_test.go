package realms

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/TrinityForeverCore/ForeverDeploy/internal/repo"
)

type fixture struct {
	dir, list, out string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	return fixture{dir: dir, list: filepath.Join(dir, "realms"), out: filepath.Join(dir, "k8s/realms")}
}

func (f fixture) realm(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(f.list, path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.list, path, "realm.env"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func root(t *testing.T) string {
	t.Helper()
	r, err := repo.Root()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// This repo's example realm list is what a site without one deploys: it must give every base, the login's and the
// bots' too, under site.defaults.env's names.
func TestThisReposExampleRealmListGivesEveryBase(t *testing.T) {
	r := root(t)
	defaults, err := repo.ReadEnv(filepath.Join(r, "site.defaults.env"))
	if err != nil {
		t.Fatal(err)
	}
	live := defaults["SITE_LIVE_GROUP"]
	out := t.TempDir()
	made, err := Write(Options{Realms: filepath.Join(r, "realms"), Out: out, Root: r, LiveGroup: live})
	if err != nil {
		t.Fatal(err)
	}
	found := make([]string, 0, len(made))
	for _, f := range made {
		rel, _ := filepath.Rel(repo.Resolve(out), f.Path)
		found = append(found, rel)
	}
	for _, want := range []string{live + "/kustomization.yaml", live + "/normal/kustomization.yaml", "login/kustomization.yaml", "bots/kustomization.yaml"} {
		if !slices.Contains(found, want) {
			t.Errorf("the example gives no %s (it gives %q)", want, found)
		}
	}
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	for _, base := range []string{live, live + "/normal", "login", "bots"} {
		if out, err := exec.Command("kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone",
			filepath.Join(out, base)).CombinedOutput(); err != nil {
			t.Errorf("%s does not render: %v: %s", base, err, out)
		}
	}
}

// The login and the bots take the live group's first realm's settings, wherever the realm list is.
func TestTheLoginAndTheBotsTakeTheLiveGroupsFirstRealm(t *testing.T) {
	f := newFixture(t)
	f.realm(t, "acme-live/pvp", "REALM_NAME=PvP\nWORLD_PORT=8086\nBOT_BRIDGE_MODEL=other\n")
	f.realm(t, "acme-live/normal", "REALM_NAME=Acme\nWORLD_PORT=8085\nBOT_BRIDGE_MODEL=small:1b\n")
	f.realm(t, "acme-ptr/normal", "REALM_NAME=PTR\nWORLD_PORT=8095\nBOT_BRIDGE_MODEL=ptr\n")
	r := root(t)
	o := Options{Realms: f.list, Out: f.out, Root: r, LiveGroup: "acme-live"}
	if _, err := Write(o); err != nil {
		t.Fatal(err)
	}
	login := read(t, filepath.Join(f.out, "login/kustomization.yaml"))
	if !strings.Contains(login, "/acme-live/normal/realm.env]") ||
		!strings.Contains(login, "/acme-live/normal/overrides/bnetserver.conf.example") {
		t.Errorf("the login does not take acme-live/normal's settings:\n%s", login)
	}
	if !strings.Contains(read(t, filepath.Join(f.out, "bots/kustomization.yaml")), "/acme-live/normal/realm.env]") {
		t.Error("the bots do not take acme-live/normal's model")
	}
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	out, err := exec.Command("kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone", filepath.Join(f.out, "bots")).
		CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "- small:1b") {
		t.Errorf("bot-chat-pull does not pull the first realm's model:\n%s", out)
	}
	// without the live group, no login and no bots: a list that lacks it is refused
	o.LiveGroup = "acme-gone"
	if _, err := Files(o); err == nil || !strings.Contains(err.Error(), "has no realm") {
		t.Errorf("a live group with no realm: %v", err)
	}
}

func TestNoGroupTakesTheLoginsOrTheBotsName(t *testing.T) {
	for _, name := range []string{Login, Bots} {
		f := newFixture(t)
		f.realm(t, name+"/normal", "WORLD_PORT=8085\n")
		if _, err := Files(Options{Realms: f.list, Out: f.out, Root: root(t)}); err == nil {
			t.Errorf("a realm group named %s was taken", name)
		}
	}
}

func TestPortsFollowWorldPortAndStubsGetNothing(t *testing.T) {
	f := newFixture(t)
	f.realm(t, "g/rp", "REALM_NAME=RP\nREALM_ID=3\nWORLD_PORT=8087\n")
	f.realm(t, "g/normal", "REALM_NAME=N\nREALM_ID=1\nWORLD_PORT=8085\n")
	f.realm(t, "g/off", "ENABLED=0\nWORLD_PORT=8090\n")
	f.realm(t, "stub", "ENABLED=0\n")
	if _, err := Write(Options{Realms: f.list, Out: f.out, Root: root(t)}); err != nil {
		t.Fatal(err)
	}
	var found []string
	_ = filepath.WalkDir(f.out, func(p string, _ os.DirEntry, _ error) error {
		if strings.HasSuffix(p, ".yaml") {
			rel, _ := filepath.Rel(f.out, p)
			found = append(found, rel)
		}
		return nil
	})
	slices.Sort(found)
	want := []string{
		"g/game-lb.yaml", "g/kustomization.yaml", "g/namespace.yaml", "g/normal/kustomization.yaml",
		"g/rbac.yaml", "g/rp/kustomization.yaml",
	}
	if !slices.Equal(found, want) {
		t.Errorf("written %q, want %q", found, want)
	}
	lb := read(t, filepath.Join(f.out, "g/game-lb.yaml"))
	if strings.Index(lb, "name: normal, port: 8085") >= strings.Index(lb, "name: rp, port: 8087") {
		t.Errorf("ports out of WORLD_PORT order:\n%s", lb)
	}
	if !strings.Contains(
		read(t, filepath.Join(f.out, "g/rp/kustomization.yaml")),
		"{ containerPort: 8087, name: world-rp }",
	) {
		t.Error("rp's kustomization lacks its port")
	}
}

func TestARemovedRealmAndGroupGoAndCheckSaysSoFirst(t *testing.T) {
	f := newFixture(t)
	f.realm(t, "g/normal", "WORLD_PORT=8085\n")
	f.realm(t, "g/pvp", "WORLD_PORT=8086\n")
	f.realm(t, "h/normal", "WORLD_PORT=8095\n")
	r := root(t)
	if _, err := Write(Options{Realms: f.list, Out: f.out, Root: r}); err != nil {
		t.Fatal(err)
	}
	if found, err := Differences(Options{Realms: f.list, Out: f.out, Root: r}); err != nil || len(found) > 0 {
		t.Fatalf("right after write: %q %v", found, err)
	}
	_ = os.RemoveAll(filepath.Join(f.list, "g/pvp"))
	_ = os.RemoveAll(filepath.Join(f.list, "h"))
	found, err := Differences(Options{Realms: f.list, Out: f.out, Root: r})
	if err != nil {
		t.Fatal(err)
	}
	for i := range found {
		found[i] = strings.Replace(found[i], repo.Resolve(f.out)+"/", "", 1)
	}
	slices.Sort(found)
	want := []string{
		"g/game-lb.yaml: would be written",
		"g/pvp: would be removed",
		"g/rbac.yaml: would be written",
		"h: would be removed",
	}
	if !slices.Equal(found, want) {
		t.Errorf("check says %q, want %q", found, want)
	}
	if _, err := Write(Options{Realms: f.list, Out: f.out, Root: r}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(f.out)
	if len(entries) != 1 || entries[0].Name() != "g" {
		t.Errorf("left %v, want only g", entries)
	}
	if _, err := os.Stat(filepath.Join(f.out, "g/pvp")); err == nil {
		t.Error("g/pvp is still there")
	}
	if strings.Contains(read(t, filepath.Join(f.out, "g/game-lb.yaml")), "pvp") {
		t.Error("the load balancer still has pvp's port")
	}
}

func TestWhatItWritesRenders(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	f := newFixture(t)
	if err := os.WriteFile(filepath.Join(f.dir, "versions.env"), []byte("AWS_CLI_TAG=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.realm(t, "g/normal", "REALM_NAME=N\nREALM_ID=1\nWORLD_PORT=8085\n")
	if _, err := Write(
		Options{Realms: f.list, Out: f.out, Root: root(t)},
	); err != nil { // paths into this repo's k8s/world, flavors/, versions.env
		t.Fatal(err)
	}
	out, err := exec.Command("kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone", filepath.Join(f.out, "g")).
		CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "aws-load-balancer-name: g") {
		t.Errorf("render lacks the load balancer's name:\n%s", out)
	}
}
