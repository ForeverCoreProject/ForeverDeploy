package realms

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/TrinityForeverCore/ForeverDeploy/internal/repo"
	"github.com/TrinityForeverCore/ForeverDeploy/internal/value"
)

// copyDir copies this checkout's from into to (files only, modes kept loose).
func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r, _ := filepath.Rel(from, p)
		dest := filepath.Join(to, r)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func setLine(t *testing.T, path, key, val string) {
	t.Helper()
	text := read(t, path)
	line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `=.*$`)
	if !line.MatchString(text) {
		t.Fatalf("%s has no %s", path, key)
	}
	if err := os.WriteFile(path, []byte(line.ReplaceAllLiteralString(text, key+"="+val)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// flavorFixture is a copy of this checkout's flavors/, k8s/ and versions.env with every flavor's login image tagged,
// and a realm list holding the example realm group of one flavor, turned on and tagged.
func flavorFixture(t *testing.T, group string) Options {
	t.Helper()
	r := root(t)
	dir := t.TempDir()
	top := filepath.Join(dir, "root")
	for _, d := range []string{"flavors", "k8s"} {
		copyDir(t, filepath.Join(r, d), filepath.Join(top, d))
	}
	copyDir(t, filepath.Join(r, "versions.env"), filepath.Join(top, "versions.env"))
	for _, v := range repo.Glob(filepath.Join(top, "flavors", "*", "versions.env")) {
		for _, k := range []string{"BNETSERVER_TAG", "AUTHSERVER_TAG"} {
			if strings.Contains(read(t, v), "\n"+k+"=\n") {
				setLine(t, v, k, "login-tag")
			}
		}
	}
	list := filepath.Join(dir, "realms")
	copyDir(t, filepath.Join(r, "realms", group), filepath.Join(list, group))
	setLine(t, filepath.Join(list, group, "normal", "realm.env"), "ENABLED", "1")
	for _, k := range []string{"WORLDSERVER_TAG", "WORLDSERVER_INIT_TAG"} {
		setLine(t, filepath.Join(list, group, "normal", "versions.env"), k, "world-tag")
	}
	return Options{Realms: list, Out: filepath.Join(dir, "bases"), Root: top}
}

func render(t *testing.T, path string) []*value.Map {
	t.Helper()
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	out, err := exec.Command("kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%s does not render: %v\n%s", path, err, out)
	}
	docs, err := value.Documents(out)
	if err != nil {
		t.Fatal(err)
	}
	objects := make([]*value.Map, 0, len(docs))
	for _, d := range docs {
		objects = append(objects, value.AsMap(d))
	}
	return objects
}

func find(objects []*value.Map, kind, name string) *value.Map {
	for _, o := range objects {
		if o.String("kind") == kind && o.Map("metadata").String("name") == name {
			return o
		}
	}
	return nil
}

func podSpec(o *value.Map) *value.Map { return o.Map("spec").Map("template").Map("spec") }

func containers(o *value.Map, key string) map[string]*value.Map {
	out := map[string]*value.Map{}
	for _, c := range podSpec(o).List(key) {
		m := value.AsMap(c)
		out[m.String("name")] = m
	}
	return out
}

// Every upstream flavor's example realm, turned on, renders as that flavor: its image, its own login server on the
// group's NLB, its own databases and game data, and no bots.
//
//nolint:gocognit,funlen // one table of expectations per flavor, checked in the order of the objects
func TestEveryFlavorsExampleRealmRendersAsThatFlavor(t *testing.T) {
	for _, c := range []struct {
		ports    map[string]int64
		group    string
		flavor   string
		image    string
		server   string
		hotfixes bool
	}{
		{
			ports: map[string]int64{"bnet": 1120, "login": 8082}, group: "wow-retail", flavor: "retail",
			image: "trinitycore-retail", server: "bnetserver", hotfixes: true,
		},
		{
			ports: map[string]int64{"bnet": 1121, "login": 8083}, group: "wow-cata-classic", flavor: "cata-classic",
			image: "trinitycore-cata-classic", server: "bnetserver", hotfixes: true,
		},
		{
			ports: map[string]int64{"bnet": 1122, "login": 8084}, group: "wow-wotlk-classic", flavor: "wotlk-classic",
			image: "trinitycore-wotlk-classic", server: "bnetserver", hotfixes: true,
		},
		{
			ports: map[string]int64{"auth": 3724}, group: "wow-wotlk", flavor: "wotlk-335",
			image: "trinitycore-wotlk-335", server: "authserver", hotfixes: false,
		},
	} {
		t.Run(c.flavor, func(t *testing.T) {
			o := flavorFixture(t, c.group)
			if _, err := Write(o); err != nil {
				t.Fatal(err)
			}
			group := render(t, filepath.Join(o.Out, c.group))
			realm := render(t, filepath.Join(o.Out, c.group, "normal"))

			// the login server: the flavor's own, from its image, with the first realm's settings
			login := find(group, "Deployment", c.server)
			if login == nil {
				t.Fatalf("no Deployment %s in the group", c.server)
			}
			lc := containers(login, "containers")[c.server]
			if got, want := lc.String("image"), "SITE_REGISTRY/"+c.image+":login-tag"; got != want {
				t.Errorf("login image %s, want %s", got, want)
			}
			if args := lc.List("args"); len(args) != 1 || args[0] != c.server {
				t.Errorf("login args %v, want [%s]", args, c.server)
			}
			if ref := value.AsMap(lc.List("envFrom")[0]).Map("configMapRef").String("name"); ref != "forever-env-normal" {
				t.Errorf("login settings from %s, want forever-env-normal", ref)
			}
			if l := login.Map("metadata").Map("labels").String("app.kubernetes.io/component"); l != "login" {
				t.Errorf("login labeled component %s", l)
			}
			named := map[string]int64{}
			for _, p := range lc.List("ports") {
				m := value.AsMap(p)
				n, _ := m.Get("containerPort")
				named[m.String("name")], _ = n.(int64)
			}
			for name, want := range c.ports {
				if named[name] != want {
					t.Errorf("login port %s is %d, want %d", name, named[name], want)
				}
			}
			for _, p := range []int64{1119, 8081} {
				for name, n := range named {
					if n == p {
						t.Errorf("login port %s is %d, the central login's", name, n)
					}
				}
			}

			// the group's NLB: the login's ports and the realm's world port, to the public pods
			lb := find(group, "Service", "game")
			if s := lb.Map("spec").Map("selector").String("forever.game/public"); s != "true" {
				t.Errorf("game NLB selects %v", value.JSON(lb.Map("spec").Map("selector")))
			}
			lbPorts := map[string]string{}
			for _, p := range lb.Map("spec").List("ports") {
				m := value.AsMap(p)
				lbPorts[m.String("name")] = m.String("targetPort")
			}
			for name := range c.ports {
				if lbPorts[name] != name {
					t.Errorf("game NLB has no %s port to the login (%v)", name, lbPorts)
				}
			}
			if lbPorts["normal"] != "world-normal" {
				t.Errorf("game NLB has no world port (%v)", lbPorts)
			}

			// its own game data
			sync := find(group, "Job", "game-data-sync")
			prefix := ""
			for _, e := range containers(sync, "containers")["sync"].List("env") {
				if m := value.AsMap(e); m.String("name") == "DATA_PREFIX" {
					prefix = m.String("value")
				}
			}
			if prefix != "data-"+c.flavor {
				t.Errorf("game data from %s/, want data-%s/", prefix, c.flavor)
			}

			// the world server: the flavor's image, no bots, a public pod
			world := find(realm, "Deployment", "world-normal")
			cs := containers(world, "containers")
			if _, ok := cs["bot-bridge"]; ok {
				t.Error("a bot-bridge sidecar on a flavor without bots")
			}
			if find(realm, "PersistentVolumeClaim", "bot-bridge-normal") != nil {
				t.Error("a bot-bridge volume on a flavor without bots")
			}
			if got, want := cs["worldserver"].String("image"), "SITE_REGISTRY/"+c.image+":world-tag"; got != want {
				t.Errorf("world image %s, want %s", got, want)
			}
			if got := containers(world, "initContainers")["wait-for-data"].String("image"); !strings.HasPrefix(got,
				"SITE_REGISTRY/"+c.image+":") {
				t.Errorf("wait-for-data image %s", got)
			}
			for _, v := range podSpec(world).List("volumes") {
				if value.AsMap(v).String("name") == "bridge" {
					t.Error("a bridge volume on a flavor without bots")
				}
			}
			for _, m := range cs["worldserver"].List("volumeMounts") {
				if value.AsMap(m).String("name") == "bridge" {
					t.Error("a bridge mount on a flavor without bots")
				}
			}
			labels := world.Map("spec").Map("template").Map("metadata").Map("labels")
			if labels.String("forever.game/public") != "true" {
				t.Error("the world server is not one of the group NLB's pods")
			}
			if !strings.Contains(value.JSON(world), `"world-normal"`) {
				t.Error("the world port is not named for the NLB")
			}

			// its own databases: the flavor's auth, world (and hotfixes), the realm's characters
			env := find(realm, "ConfigMap", "forever-env-normal").Map("data")
			suffix := strings.ReplaceAll(c.flavor, "-", "_")
			for k, want := range map[string]string{
				"AUTH_DB": "auth_" + suffix, "WORLD_DB": "world_" + suffix, "CHARACTERS_DB": "characters_" + suffix,
				"FLAVOR": c.flavor,
			} {
				if env.String(k) != want {
					t.Errorf("%s=%s, want %s", k, env.String(k), want)
				}
			}
			if got := env.String("HOTFIXES_DB"); (got != "") != c.hotfixes {
				t.Errorf("HOTFIXES_DB=%q on a flavor with hotfixes=%v", got, c.hotfixes)
			}
			keep := find(realm, "CronJob", "realm-keep-online-normal")
			if cmd := value.JSON(
				keep,
			); !strings.Contains(cmd, "$AUTH_DB\\\\`.realmlist") ||
				strings.Contains(cmd, "auth.realmlist") {
				t.Errorf("realm-keep-online does not use the flavor's auth database: %s", value.JSON(keep))
			}
		})
	}
}

// A flavor's realm turned on before its image is built is refused, not rendered with an empty tag.
func TestAFlavorRealmIsRefusedUntilItsImageIsBuilt(t *testing.T) {
	o := flavorFixture(t, "wow-wotlk")
	setLine(t, filepath.Join(o.Root, "flavors", "wotlk-335", "versions.env"), "AUTHSERVER_TAG", "")
	if _, err := Files(o); err == nil || !strings.Contains(err.Error(), "AUTHSERVER_TAG is empty") {
		t.Errorf("an unbuilt login image: %v", err)
	}
	o = flavorFixture(t, "wow-retail")
	setLine(t, filepath.Join(o.Realms, "wow-retail", "normal", "versions.env"), "WORLDSERVER_TAG", "")
	if _, err := Files(o); err == nil || !strings.Contains(err.Error(), "WORLDSERVER_TAG is empty") {
		t.Errorf("an unbuilt world image: %v", err)
	}
}

// The example realms of the upstream flavors are off: they give nothing until a site turns one on.
func TestTheFlavorsExampleRealmsAreOff(t *testing.T) {
	r := root(t)
	for _, g := range []string{"wow-retail", "wow-cata-classic", "wow-wotlk-classic", "wow-wotlk"} {
		env := repo.Env(filepath.Join(r, "realms", g, "normal", "realm.env"))
		if env["ENABLED"] != "0" {
			t.Errorf("realms/%s/normal is not ENABLED=0", g)
		}
		if _, err := ReadFlavor(r, env["FLAVOR"]); err != nil {
			t.Errorf("realms/%s/normal: %v", g, err)
		}
	}
}

// A group's realms share its game data and login server, so they run one flavor.
func TestAGroupRunsOneFlavor(t *testing.T) {
	o := flavorFixture(t, "wow-retail")
	copyDir(t, filepath.Join(o.Realms, "wow-retail", "normal"), filepath.Join(o.Realms, "wow-retail", "pvp"))
	pvp := filepath.Join(o.Realms, "wow-retail", "pvp", "realm.env")
	setLine(t, pvp, "WORLD_PORT", "8106")
	setLine(t, pvp, "FLAVOR", "cata-classic")
	if _, err := Files(o); err == nil || !strings.Contains(err.Error(), "mixes flavors") {
		t.Errorf("a group of two flavors: %v", err)
	}
}

// Every flavor of this checkout reads, and only the central login's has bots.
func TestEveryFlavorReads(t *testing.T) {
	r := root(t)
	found := 0
	for _, d := range repo.Glob(filepath.Join(r, "flavors", "*", "deploy.env")) {
		name := filepath.Base(filepath.Dir(d))
		f, err := ReadFlavor(r, name)
		if err != nil {
			t.Error(err)
			continue
		}
		found++
		if f.Bots != (name == Central) || f.CentralLogin != (name == Central) {
			t.Errorf("flavor %s: bots %v, central login %v", name, f.Bots, f.CentralLogin)
		}
	}
	if found != 5 {
		t.Errorf("%d flavors read, want forever, retail, cata-classic, wotlk-classic and wotlk-335", found)
	}
}

// A deploy.env that says something impossible is refused with what is wrong.
func TestABadDeployEnvIsRefused(t *testing.T) {
	o := flavorFixture(t, "wow-retail")
	deploy := filepath.Join(o.Root, "flavors", "retail", "deploy.env")
	for _, c := range []struct{ key, val, says string }{
		{"BOTS", "1", "only the central login's flavor"},
		{"LOGIN_SERVER", "worldserver", "neither bnetserver nor authserver"},
		{"LOGIN_PORT", "99999", "not a TCP port"},
		{"DATA_PREFIX", "", "not a bucket prefix"},
	} {
		before := read(t, deploy)
		setLine(t, deploy, c.key, c.val)
		if _, err := ReadFlavor(o.Root, "retail"); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s=%s: %v", c.key, c.val, err)
		}
		if err := os.WriteFile(deploy, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadFlavor(o.Root, "no-such-flavor"); err == nil {
		t.Error("a flavor with no deploy.env read")
	}
}

// A checkout from before deploy.env (a site's submodule pinned to one) still reads forever as it was, and the
// built-in copy is what flavors/forever/deploy.env says.
func TestForeverWithoutDeployEnvIsWhatItsDeployEnvSays(t *testing.T) {
	f, err := ReadFlavor(t.TempDir(), Central)
	if err != nil {
		t.Fatal(err)
	}
	r := root(t)
	read, err := ReadFlavor(r, Central)
	if err != nil {
		t.Fatal(err)
	}
	read.LoginTag = ""
	if fmt.Sprintf("%+v", f) != fmt.Sprintf("%+v", read) {
		t.Errorf("built in %+v, flavors/forever/deploy.env %+v", f, read)
	}
	if _, err := ReadFlavor(t.TempDir(), "retail"); err == nil {
		t.Error("another flavor without deploy.env read")
	}
}
