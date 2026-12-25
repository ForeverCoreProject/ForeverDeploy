package realm

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

const lb = "  ports:\n    - { name: normal, port: 8095, targetPort: world-normal, protocol: TCP }\n"

// A fixture is a ForeverDeploy checkout (root) and a site repo (site) whose realms/ is the realm list, each a git
// repository of its own.
type fixture struct {
	t    *testing.T
	tool *Tool
	root string
	site string
}

func setUp(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, root: t.TempDir(), site: t.TempDir()}
	f.tool = &Tool{
		Root:      f.root,
		Realms:    filepath.Join(f.site, "realms"),
		FromSite:  true,
		Say:       func(string) {},
		Login:     "wow-forever-login",
		LiveGroup: "wow-forever-live",
		Sleep:     func(time.Duration) {},
		Now:       time.Now,
	}
	f.tool.Kubectl = func(string, string, ...string) (string, error) { return "", errors.New("no cluster in a test") }
	f.tool.Check = func(string, string) error { return nil }
	f.realm(
		"wow-forever-live",
		"REALM_ID=70\nREALM_NAME=Forever\nREALM_TYPE=pve\nWORLD_PORT=8085\nCHARACTERS_DB=characters\n",
	)
	f.realm(
		"wow-forever-ptr",
		"REALM_ID=80\nREALM_NAME=PTR\nREALM_TYPE=pve\nREALM_GROUP=2\nWORLD_PORT=8095\nCHARACTERS_DB=characters_ptr\nWORLD_DB=world_ptr\nAUTH_UPDATES=0\n",
	)
	f.write("versions.env", "MYSQL_TAG=8.4\n")
	f.write("flavors/forever/deploy.env",
		"LOGIN=central\nLOGIN_SERVER=bnetserver\nLOGIN_PORT=1119\nLOGIN_REST_PORT=8081\nDATA_PREFIX=data\nBOTS=1\n")
	f.write("flavors/forever/versions.env", "SERVER_IMAGE=forever-worldserver\n")
	f.write(".gitignore", "build/\n")
	f.git(f.root, "init", "-q")
	f.git(f.root, "add", "-A")
	f.git(f.root, "commit", "-q", "-m", "checkout")
	f.git(f.site, "init", "-q")
	f.commit()
	return f
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// write writes a file of the checkout.
func (f *fixture) write(path, text string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.root, path), text)
}

// read reads a file of the checkout.
func (f *fixture) read(path string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, path))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// realm writes a group's normal realm into the site's realm list.
func (f *fixture) realm(group, settings string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.site, "realms", group, "normal", "realm.env"), settings)
	writeFile(f.t, filepath.Join(f.site, "realms", group, "normal", "versions.env"), "WORLDSERVER_TAG=v1\n")
}

// git runs git in dir as nobody in particular: no signing, no hooks, no user identity.
func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command(
		"git",
		append(
			[]string{
				"-c",
				"user.name=t",
				"-c",
				"user.email=t@t",
				"-c",
				"commit.gpgsign=false",
				"-c",
				"core.hooksPath=/dev/null",
			},
			args...,
		)...,
	)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// commit commits the site.
func (f *fixture) commit() {
	f.git(f.site, "add", "-A")
	f.git(f.site, "commit", "-q", "-m", "x")
}

func wish(realm string) Wish { return Wish{Realm: realm, Type: "pvp", Name: "PTR PvP"} }

func (f *fixture) refused(err error, text string) {
	f.t.Helper()
	var r *RefusedError
	if !errors.As(err, &r) || !strings.Contains(r.Msg, text) {
		f.t.Errorf("got %v, want a refusal with %q", err, text)
	}
}

func (f *fixture) add(w Wish) Plan {
	f.t.Helper()
	p, err := f.tool.Add(w)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) remove(realm string) {
	f.t.Helper()
	if _, err := f.tool.Remove(realm); err != nil {
		f.t.Fatal(err)
	}
}

func TestAdd(t *testing.T) {
	f := setUp(t)
	p := f.add(wish("wow-forever-ptr/pvp"))
	if got := value.JSON(
		[]any{mustGet(p, "id"), mustGet(p, "port"), mustGet(p, "characters")},
	); got != `[81, 8096, "characters_ptr_pvp"]` {
		t.Errorf("id, port, characters = %s", got)
	}
	env := repo.Env(filepath.Join(f.site, "realms/wow-forever-ptr/pvp/realm.env"))
	want := map[string]string{
		"REALM_ID":       "81",
		"REALM_TYPE":     "pvp",
		"REALM_NAME":     "PTR PvP",
		"REALM_GROUP":    "2",
		"WORLD_PORT":     "8096",
		"WORLD_DB":       "world_ptr",
		"CHARACTERS_DB":  "characters_ptr_pvp",
		"PLAYERBOT_DB":   "playerbot_ptr_pvp",
		"AUTH_UPDATES":   "0",
		"REALM_SECURITY": "3",
	}
	if !maps.Equal(env, want) {
		t.Errorf("realm.env\n got  %v\n want %v", env, want)
	}
	// the kustomizations it checks the realm with, in the checkout's build/bases/
	text := f.read("build/bases/wow-forever-ptr/pvp/kustomization.yaml")
	if strings.Contains(text, "normal") {
		t.Error("the new realm's kustomization names normal")
	}
	if !strings.Contains(text, "{ containerPort: 8096, name: world-pvp }") {
		t.Error("the new realm's kustomization lacks its port")
	}
	here := filepath.Join(f.root, "build/bases/wow-forever-ptr/pvp")
	mine := repo.Resolve(filepath.Join(f.site, "realms/wow-forever-ptr/pvp/realm.env"))
	if rel, err := filepath.Rel(repo.Resolve(here), mine); err != nil || !strings.Contains(text, ", "+rel+"]") {
		t.Errorf("the new realm's kustomization does not read the site's realm.env (%s):\n%s", rel, text)
	}
	if !strings.HasSuffix(
		f.read("build/bases/wow-forever-ptr/game-lb.yaml"),
		lb+"    - { name: pvp, port: 8096, targetPort: world-pvp, protocol: TCP }\n",
	) {
		t.Error("the group's load balancer lacks the new port, last")
	}
	if !strings.Contains(f.read("build/bases/wow-forever-ptr/rbac.yaml"), `"world-normal", "world-pvp"`) {
		t.Error("the website's rights lack the new world server")
	}
}

// add and remove change the site's realm list and nothing in the checkout.
func TestAddAndRemoveWriteInTheSiteAlone(t *testing.T) {
	f := setUp(t)
	f.add(wish("wow-forever-ptr/pvp"))
	if status := f.git(f.root, "status", "--porcelain"); status != "" {
		t.Errorf("add changed the checkout:\n%s", status)
	}
	if status := f.git(f.site, "status", "--porcelain"); status != "?? realms/wow-forever-ptr/pvp/\n" {
		t.Errorf("add changed in the site:\n%s", status)
	}
	f.commit()
	f.remove("wow-forever-ptr/pvp")
	if status := f.git(f.root, "status", "--porcelain"); status != "" {
		t.Errorf("remove changed the checkout:\n%s", status)
	}
	if status := f.git(
		f.site,
		"status",
		"--porcelain",
	); !strings.Contains(
		status,
		" D realms/wow-forever-ptr/pvp/realm.env",
	) {
		t.Errorf("remove did not take the realm out of the site:\n%s", status)
	}
}

func TestRemoveUndoesAdd(t *testing.T) {
	f := setUp(t)
	f.add(wish("wow-forever-ptr/pvp"))
	f.remove("wow-forever-ptr/pvp")
	if status := f.git(f.site, "status", "--porcelain"); status != "" {
		t.Errorf("left behind:\n%s", status)
	}
}

// The checkout's example is never a realm list to change: without a site's own, plan, add and remove refuse.
func TestTheExampleRealmListIsNeverChanged(t *testing.T) {
	f := setUp(t)
	writeFile(t, filepath.Join(f.root, "realms/wow-forever-ptr/normal/realm.env"), "REALM_ID=80\nWORLD_PORT=8095\n")
	writeFile(t, filepath.Join(f.root, "site.defaults.env"), "SITE_LOGIN_NAMESPACE=wow-forever-login\n")
	tool, err := New(f.root, t.TempDir(), func(string) {}) // a site with no realms/
	if err != nil {
		t.Fatal(err)
	}
	if tool.FromSite || tool.Realms != filepath.Join(f.root, "realms") {
		t.Fatalf("realm list %s (the site's: %v), want the checkout's example", tool.Realms, tool.FromSite)
	}
	_, err = tool.Plan(wish("wow-forever-ptr/pvp"))
	f.refused(err, "Your site has no realm list")
	_, err = tool.Add(wish("wow-forever-ptr/pvp"))
	f.refused(err, "Your site has no realm list")
	_, err = tool.Remove("wow-forever-ptr/normal")
	f.refused(err, "Your site has no realm list")
	if _, err := os.Stat(filepath.Join(f.root, "realms/wow-forever-ptr/pvp")); err == nil {
		t.Error("add wrote into the example")
	}
}

// New takes the site's realm list, and its site.env's names over the defaults.
func TestNewReadsTheSite(t *testing.T) {
	f := setUp(t)
	writeFile(t, filepath.Join(f.root, "site.defaults.env"),
		"SITE_LOGIN_NAMESPACE=wow-forever-login\nSITE_LIVE_GROUP=wow-forever-live\n")
	writeFile(t, filepath.Join(f.site, "site.env"), "SITE_LIVE_GROUP=acme-live\n")
	t.Setenv("SITE_LOGIN_NAMESPACE", "")
	tool, err := New(f.root, f.site, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if !tool.FromSite || tool.Realms != filepath.Join(f.site, "realms") {
		t.Errorf("realm list %s (the site's: %v), want the site's", tool.Realms, tool.FromSite)
	}
	if tool.LiveGroup != "acme-live" || tool.Login != "wow-forever-login" {
		t.Errorf("live group %q, login %q", tool.LiveGroup, tool.Login)
	}
}

// A site's own live group names its databases as the defaults' does: the live group's take no group name, another
// group's take its own less what it shares with the live group's.
func TestASitesOwnGroupNamesItsDatabases(t *testing.T) {
	f := setUp(t)
	f.tool.LiveGroup = "acme-live"
	f.realm("acme-live", "REALM_ID=90\nREALM_NAME=Acme\nREALM_TYPE=pve\nWORLD_PORT=8105\nCHARACTERS_DB=characters_x\n")
	f.realm("acme-ptr", "REALM_ID=91\nREALM_NAME=Acme PTR\nREALM_TYPE=pve\nWORLD_PORT=8115\nAUTH_UPDATES=0\n")
	for realm, want := range map[string]string{"acme-live/pvp": "characters_pvp", "acme-ptr/pvp": "characters_ptr_pvp"} {
		w := wish(realm)
		w.Name = "Acme " + strings.ReplaceAll(realm, "/", " ")
		p, err := f.tool.Plan(w)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.String("characters"); got != want {
			t.Errorf("%s: characters %s, want %s", realm, got, want)
		}
	}
}

// A realm removed while the realm list was still in the checkout keeps its id: the checkout's history counts too.
func TestAnIDFromTheCheckoutsHistoryNeverComesBack(t *testing.T) {
	f := setUp(t)
	f.write("realms/wow-forever-ptr/old/realm.env", "REALM_ID=95\nCHARACTERS_DB=characters_ptr_pvp\n")
	f.git(f.root, "add", "-A")
	f.git(f.root, "commit", "-q", "-m", "a realm of old")
	f.git(f.root, "rm", "-rq", "realms")
	f.git(f.root, "commit", "-q", "-m", "realms moved to the site")
	p, err := f.tool.Plan(wish("wow-forever-ptr/pvp"))
	if err != nil {
		t.Fatal(err)
	}
	if got := value.JSON([]any{mustGet(p, "id"), mustGet(p, "characters")}); got != `[96, "characters_ptr_pvp_96"]` {
		t.Errorf("id, characters = %s", got)
	}
}

func TestARemovedRealmsIDAndDatabasesNeverComeBack(t *testing.T) {
	f := setUp(t)
	f.add(wish("wow-forever-ptr/pvp"))
	f.commit()
	f.remove("wow-forever-ptr/pvp")
	f.commit()
	w := wish("wow-forever-ptr/pvp")
	w.Name = "PTR again"
	p, err := f.tool.Plan(w)
	if err != nil {
		t.Fatal(err)
	}
	if got := value.JSON([]any{mustGet(p, "id"), mustGet(p, "characters")}); got != `[82, "characters_ptr_pvp_82"]` {
		t.Errorf("id, characters = %s", got)
	}
}

func TestWhatCannotBeAdded(t *testing.T) {
	f := setUp(t)
	plan := func(w Wish) error {
		_, err := f.tool.Plan(w)
		return err
	}
	with := func(realm string, change func(*Wish)) Wish {
		w := wish(realm)
		change(&w)
		return w
	}
	f.refused(plan(wish("wow-forever-ptr/normal")), "exists")
	f.refused(plan(wish("nope/pvp")), "no realm group")
	f.refused(plan(with("wow-forever-ptr/second", func(w *Wish) { w.Type = "pve" })), "already has a Normal realm")
	f.refused(plan(with("wow-forever-ptr/pvp", func(w *Wish) { w.Name = "forever" })), "Another realm")
	for _, bad := range []string{"a'b", "$(id)", `a\`, " a", "a\nb", strings.Repeat("x", 33)} {
		f.refused(plan(with("wow-forever-ptr/pvp", func(w *Wish) { w.Name = bad })), "A name is")
	}
	for _, bad := range []string{"wow-forever-ptr/../x", "wow-forever-ptr", "wow-forever-ptr/Pvp", "../pvp"} {
		f.refused(plan(wish(bad)), "A realm is")
	}
	f.add(with("wow-forever-ptr/rp", func(w *Wish) { w.Type, w.Name = "rp", "PTR RP" }))
	f.refused(plan(with("wow-forever-ptr/rppvp", func(w *Wish) { w.Type = "rppvp" })), "already has a Roleplay realm")
}

func TestWhatCannotBeRemoved(t *testing.T) {
	f := setUp(t)
	remove := func(realm string) error {
		_, err := f.tool.Remove(realm)
		return err
	}
	f.refused(remove("wow-forever-live/normal"), "is the first realm: it keeps")
	f.refused(remove("wow-forever-ptr/normal"), "last realm")
	f.add(wish("wow-forever-ptr/pvp"))
	f.refused(remove("wow-forever-ptr/normal"), "first realm of")
	f.refused(f.tool.Retire("wow-forever-ptr/pvp", Cluster{Context: "x", DryRun: true}), "still in the realm list")
}

func TestRoom(t *testing.T) {
	node := value.NewMap(
		"metadata",
		value.NewMap("name", "n"),
		"status",
		value.NewMap("allocatable", value.NewMap("memory", "15031248Ki")),
	)
	pod := func(name any, memory string) *value.Map {
		return value.NewMap(
			"metadata",
			value.NewMap("namespace", "g", "labels", value.NewMap("forever.game/data", "true")),
			"status",
			value.NewMap("phase", "Running"),
			"spec",
			value.NewMap(
				"nodeName",
				name,
				"containers",
				[]any{value.NewMap("resources", value.NewMap("requests", value.NewMap("memory", memory)))},
			),
		)
	}
	fits := func(pods ...*value.Map) string {
		said, err := Fits([]*value.Map{node}, pods, "g")
		if err != nil {
			t.Fatal(err)
		}
		return said
	}
	if said := fits(pod("n", "7Gi")); said != "" {
		t.Errorf("one fits: %q", said)
	}
	if said := fits(pod("n", "7Gi"), pod("n", "7Gi")); !strings.Contains(said, "will not fit") {
		t.Errorf("two: %q", said)
	}
	if said := fits(pod("n", "7Gi"), pod(nil, "7Gi")); !strings.Contains(said, "will not fit") {
		t.Errorf("one already waits for that room: %q", said)
	}
	if said := fits(); !strings.Contains(said, "nothing says") {
		t.Errorf("none: %q", said)
	}
}

type call struct {
	stdin string
	args  []string
}

func TestRetireKeepsTheDatabasesAndStopsFirst(t *testing.T) {
	f := setUp(t)
	f.add(wish("wow-forever-ptr/pvp"))
	f.commit()
	f.remove("wow-forever-ptr/pvp")
	var calls []call
	data := value.NewMap(
		"REALM_ID",
		"81",
		"AUTH_UPDATES",
		"0",
		"REALM_NAME",
		"PTR PvP",
		"CHARACTERS_DB",
		"characters_ptr_pvp",
	)
	f.tool.Kubectl = func(_, stdin string, args ...string) (string, error) {
		calls = append(calls, call{stdin, args})
		if slices.Contains(args, "configmap") {
			return value.JSON(value.NewMap("data", data)), nil
		}
		if slices.Contains(args, "job") {
			return value.JSON(value.NewMap("status", value.NewMap("succeeded", int64(1)))), nil
		}
		return "", nil
	}
	if err := f.tool.Retire("wow-forever-ptr/pvp", Cluster{Context: "x"}); err != nil {
		t.Fatal(err)
	}
	var done []string
	for _, c := range calls {
		if slices.Contains(c.args, "get") {
			continue
		}
		for _, w := range c.args {
			if slices.Contains([]string{"get", "scale", "create", "delete"}, w) {
				done = append(done, w)
				break
			}
		}
	}
	if !slices.Equal(done, []string{"scale", "create", "delete"}) {
		t.Errorf("did %q, want scale, create, delete", done)
	}
	var sql string
	for _, c := range calls {
		if slices.Contains(c.args, "create") {
			sql = c.stdin
		}
	}
	if !strings.Contains(sql, "DELETE FROM auth.realmlist WHERE id=81;") || strings.Contains(sql, "DROP") {
		t.Errorf("the SQL job: %s", sql)
	}
	for _, c := range calls {
		if (slices.Contains(c.args, "scale") || slices.Contains(c.args, "delete")) &&
			!slices.Contains(c.args, "forever.game/group=wow-forever-ptr,forever.game/realm=pvp") {
			t.Errorf("not by the realm's labels: %q", c.args)
		}
	}
	data.Set("REALM_ID", "70")
	f.refused(f.tool.Retire("wow-forever-ptr/pvp", Cluster{Context: "x"}), "a realm that stays")
}

// A flavor's realm gets its flavor's own databases (flavor.env) besides its characters; a forever realm only its own.
func TestDatabasesIncludeTheFlavorsOwn(t *testing.T) {
	f := setUp(t)
	f.write(
		"flavors/retail/flavor.env",
		"CLIENT_BUILD=1\nAUTH_DB=auth_retail\nWORLD_DB=world_retail\nHOTFIXES_DB=hotfixes_retail\n",
	)
	f.realm("wow-retail", "FLAVOR=retail\nREALM_ID=1\nREALM_NAME=Retail\nREALM_TYPE=pve\nWORLD_PORT=8105\n"+
		"DB_USER=trinity\nCHARACTERS_DB=characters_retail\n")
	var sent []string
	f.tool.Kubectl = func(_, stdin string, _ ...string) (string, error) {
		sent = append(sent, stdin)
		return "", nil
	}
	if err := f.tool.Databases("wow-retail/normal", Cluster{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(sent, "\n")
	for _, db := range []string{"auth_retail", "world_retail", "hotfixes_retail", "characters_retail"} {
		if !strings.Contains(all, "CREATE DATABASE IF NOT EXISTS "+db+" ") {
			t.Errorf("no %s in %s", db, all)
		}
	}
	sent = nil
	f.realm("wow-forever-live", "REALM_ID=70\nREALM_NAME=Forever\nREALM_TYPE=pve\nWORLD_PORT=8085\nDB_USER=trinity\n"+
		"CHARACTERS_DB=characters\n")
	if err := f.tool.Databases("wow-forever-live/normal", Cluster{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(sent, "\n"); strings.Contains(all, "auth") || !strings.Contains(all, "characters") {
		t.Errorf("a forever realm's databases: %s", all)
	}
}
