package repo

import (
	"os"
	"path/filepath"
	"testing"
)

// A site's own realm list wins; a site without one, or no site, falls back to the checkout's example.
func TestTheRealmListIsTheSitesElseTheExample(t *testing.T) {
	root, site := t.TempDir(), t.TempDir()
	example := filepath.Join(root, "realms")
	for _, given := range []string{"", site, filepath.Join(site, "missing")} {
		if dir, mine := RealmList(given, root); dir != example || mine {
			t.Errorf("site %q: %s (the site's: %v), want the example", given, dir, mine)
		}
	}
	if err := os.Mkdir(filepath.Join(site, "realms"), 0o755); err != nil {
		t.Fatal(err)
	}
	if dir, mine := RealmList(site, root); dir != filepath.Join(site, "realms") || !mine {
		t.Errorf("%s (the site's: %v), want the site's", dir, mine)
	}
	// a file named realms is not a realm list
	file := t.TempDir()
	if err := os.WriteFile(filepath.Join(file, "realms"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if dir, mine := RealmList(file, root); dir != example || mine {
		t.Errorf("a file named realms: %s (the site's: %v)", dir, mine)
	}
}

func TestSiteValuesAreSiteEnvOverTheDefaults(t *testing.T) {
	root, site := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "site.defaults.env"), []byte("A=default\nB=default\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, err := SiteValues(root, site); err != nil || v["A"] != "default" {
		t.Errorf("no site.env: %v %v", v, err)
	}
	if err := os.WriteFile(filepath.Join(site, "site.env"), []byte("A=mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, err := SiteValues(root, site); err != nil || v["A"] != "mine" || v["B"] != "default" {
		t.Errorf("with site.env: %v %v", v, err)
	}
}

func TestSiteDirIsGivenElseTheEnvironment(t *testing.T) {
	t.Setenv("SITE_DIR", "/from/env")
	if got := SiteDir("/given"); got != "/given" {
		t.Errorf("given: %s", got)
	}
	if got := SiteDir(""); got != "/from/env" {
		t.Errorf("from the environment: %s", got)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if got := SiteDir("~/site"); got != filepath.Join(home, "site") {
		t.Errorf("~/site: %s", got)
	}
}

func TestFillDerivedLauncherTag(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("site.defaults.env", "SITE_LAUNCHER_REPO=Org/ForeverLauncher\n")
	write("versions.env", "LAUNCHER_TAG=v1.15.0\n")

	site := map[string]string{"SITE_LAUNCHER_REPO": "Org/ForeverLauncher"}
	if err := FillDerived(root, site); err != nil || site["SITE_LAUNCHER_TAG"] != "v1.15.0" {
		t.Fatalf("default repo: %v, tag %q, want versions.env's v1.15.0", err, site["SITE_LAUNCHER_TAG"])
	}

	site = map[string]string{"SITE_LAUNCHER_REPO": "me/ForeverLauncher", "SITE_LAUNCHER_TAG": "v1.0.0"}
	if err := FillDerived(root, site); err != nil || site["SITE_LAUNCHER_TAG"] != "v1.0.0" {
		t.Fatalf("own tag: %v, tag %q, want the site's v1.0.0", err, site["SITE_LAUNCHER_TAG"])
	}

	// a fork's launcher with this repo's release would offer a release the fork does not have
	site = map[string]string{"SITE_LAUNCHER_REPO": "me/ForeverLauncher"}
	if err := FillDerived(root, site); err == nil {
		t.Fatalf("another repo without a tag was given %q", site["SITE_LAUNCHER_TAG"])
	}
}
