package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realms"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

func copyTree(t *testing.T, from, to string) {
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

func replaceIn(t *testing.T, path, old, updated string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s has no %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, updated, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A realm group of an upstream flavor, and its realm, become Argo CD apps whose overlays give what make render gives:
// the flavor's image takes the site's registry and keeps its own tag (Kargo moves forever's alone).
func TestAFlavorsGroupAndRealmOverlaysAreWhatMakeRenderGives(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	r := root(t)
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	for _, d := range []string{"flavors", "k8s", "versions.env"} {
		copyTree(t, filepath.Join(r, d), filepath.Join(tree, d))
	}
	replaceIn(t, filepath.Join(tree, "flavors", "wotlk-335", "versions.env"), "AUTHSERVER_TAG=\n", "AUTHSERVER_TAG=t1\n")
	list := filepath.Join(dir, "realms")
	copyTree(t, filepath.Join(r, "realms", "wow-wotlk"), filepath.Join(list, "wow-wotlk"))
	realm := filepath.Join(list, "wow-wotlk", "normal")
	replaceIn(t, filepath.Join(realm, "realm.env"), "\nENABLED=0\n", "\nENABLED=1\n")
	if err := os.WriteFile(filepath.Join(realm, "versions.env"),
		[]byte("WORLDSERVER_TAG=t1\nWORLDSERVER_INIT_TAG=t1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitopsDir := filepath.Join(dir, "gitops")
	if _, err := realms.Write(realms.Options{Realms: list, Out: filepath.Join(gitopsDir, Bases), Root: tree}); err != nil {
		t.Fatal(err)
	}
	apps, err := Apps(list, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := map[string]string{
		"SITE_REGISTRY": "registry.example", "SITE_DB_HOST": "db.example",
		"SITE_WOW_WOTLK_ADDRESS": "192.0.2.9", "SITE_DATA_BUCKET": "bucket.example",
		"SITE_LOGIN_NAMESPACE": "wow-forever-login",
	}
	checked := 0
	for _, a := range apps {
		if !strings.HasPrefix(a.Name, "wow-wotlk") {
			continue
		}
		objects, err := Render(filepath.Join(gitopsDir, a.Path))
		if err != nil {
			t.Fatal(err)
		}
		k := overlay(t, objects, "../../"+a.Path, s, nil)
		if !strings.Contains(toYAML(k), "registry.example/trinitycore-wotlk-335") {
			t.Errorf("%s: the flavor's image does not take the site's registry:\n%s", a.Name, toYAML(k))
		}
		path := filepath.Join(gitopsDir, "apps", a.Name, "kustomization.yaml")
		if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
			t.Fatal(mkErr)
		}
		if wErr := os.WriteFile(path, []byte(Header+toYAML(k)), 0o644); wErr != nil {
			t.Fatal(wErr)
		}
		count, same, err := checkOne(path, s)
		if err != nil {
			t.Fatal(err)
		}
		if !same || count == 0 {
			t.Errorf("%s: %d objects, not what make render gives", a.Name, count)
		}
		checked++
	}
	if checked != 2 {
		t.Errorf("%d of the flavor's apps checked, want its group and its realm", checked)
	}
}

// The central login is shared by live and the PTR: it is in no Kargo stage, and its overlay takes the forever flavor's
// BNETSERVER_TAG (a ForeverBnetServer release, forever-bnetserver), never a version Kargo kept.
func TestTheLoginIsInNoStageAndTakesBnetserverTag(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("no kubectl")
	}
	r := root(t)
	gitopsDir := filepath.Join(t.TempDir(), "gitops")
	opts := realms.Options{
		Realms: filepath.Join(r, "realms"), Out: filepath.Join(gitopsDir, Bases), Root: r, LiveGroup: "wow-forever-live",
	}
	if _, err := realms.Write(opts); err != nil {
		t.Fatal(err)
	}
	objects, err := Render(filepath.Join(gitopsDir, Bases, "login"))
	if err != nil {
		t.Fatal(err)
	}
	flavor, err := repo.ReadEnv(filepath.Join(r, "flavors", "forever", "versions.env"))
	if err != nil {
		t.Fatal(err)
	}
	s := map[string]string{
		"SITE_REGISTRY": "registry.example", "SITE_LOGIN_NAMESPACE": "wow-forever-login", "SITE_DB_HOST": "db.example",
	}
	for _, o := range objects {
		var found []pointed
		stringsIn(o, "", &found)
		for _, p := range found {
			for _, tok := range token.FindAllString(p.text, -1) {
				if _, ok := s[tok]; !ok {
					s[tok] = "x"
				}
			}
		}
	}
	k := overlay(t, objects, "../../"+Bases+"/login", s, map[string]any{
		"SITE_REGISTRY/forever-bnetserver": "v9.9.9", "SITE_REGISTRY/forever-worldserver": "v9.9.9",
	})
	var tag any
	for _, i := range k.List("images") {
		image := value.AsMap(i)
		if image.String("name") == "SITE_REGISTRY/forever-bnetserver" {
			tag, _ = image.Get("newTag")
		}
		if strings.Contains(image.String("name"), "forever-worldserver") {
			t.Errorf("the login runs the world server's image: %s", toYAML(image))
		}
	}
	if tag != flavor["BNETSERVER_TAG"] {
		t.Errorf(
			"the login's forever-bnetserver at %v, want BNETSERVER_TAG %s:\n%s",
			tag,
			flavor["BNETSERVER_TAG"],
			toYAML(k),
		)
	}
	w := &writing{stages: Stages{}}
	if stage := w.stage("login", k); stage != "" || len(w.stages) != 0 {
		t.Errorf("the login is in stage %q (%v), want none", stage, w.stages)
	}
}
