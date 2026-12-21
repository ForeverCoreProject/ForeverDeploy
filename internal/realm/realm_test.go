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

	"github.com/blairham/ForeverDeploy/internal/realms"
	"github.com/blairham/ForeverDeploy/internal/repo"
	"github.com/blairham/ForeverDeploy/internal/value"
)

const lb = "  ports:\n    - { name: normal, port: 8095, targetPort: world-normal, protocol: TCP }\n"

type fixture struct {
	t    *testing.T
	tool *Tool
	root string
}

func setUp(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, root: t.TempDir()}
	f.tool = &Tool{
		Root:  f.root,
		Say:   func(string) {},
		Login: "wow-forever-login",
		Sleep: func(time.Duration) {},
		Now:   time.Now,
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
	if _, err := realms.Write(filepath.Join(f.root, "realms"), filepath.Join(f.root, "k8s/realms"), f.root); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q")
	f.commit()
	return f
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.root, path)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, path), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, path))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) realm(group, settings string) {
	f.write("realms/"+group+"/normal/realm.env", settings)
	f.write("realms/"+group+"/normal/versions.env", "WORLDSERVER_TAG=v1\n")
}

// git runs git in the fixture as nobody in particular: no signing, no hooks, no user identity.
func (f *fixture) git(args ...string) string {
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
	cmd.Dir = f.root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func (f *fixture) commit() {
	f.git("add", "-A")
	f.git("commit", "-q", "-m", "x")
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
	env := repo.Env(filepath.Join(f.root, "realms/wow-forever-ptr/pvp/realm.env"))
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
	text := f.read("k8s/realms/wow-forever-ptr/pvp/kustomization.yaml")
	if strings.Contains(text, "normal") {
		t.Error("the new realm's kustomization names normal")
	}
	if !strings.Contains(text, "{ containerPort: 8096, name: world-pvp }") {
		t.Error("the new realm's kustomization lacks its port")
	}
	if !strings.HasSuffix(
		f.read("k8s/realms/wow-forever-ptr/game-lb.yaml"),
		lb+"    - { name: pvp, port: 8096, targetPort: world-pvp, protocol: TCP }\n",
	) {
		t.Error("the group's load balancer lacks the new port, last")
	}
	if !strings.Contains(f.read("k8s/realms/wow-forever-ptr/rbac.yaml"), `"world-normal", "world-pvp"`) {
		t.Error("the website's rights lack the new world server")
	}
}

func TestRemoveUndoesAdd(t *testing.T) {
	f := setUp(t)
	f.add(wish("wow-forever-ptr/pvp"))
	f.remove("wow-forever-ptr/pvp")
	if status := f.git("status", "--porcelain"); status != "" {
		t.Errorf("left behind:\n%s", status)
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
	f.refused(f.tool.Retire("wow-forever-ptr/pvp", Cluster{Context: "x", DryRun: true}), "still in this checkout")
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
