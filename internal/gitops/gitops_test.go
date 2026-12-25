package gitops

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

// Offline: no cluster, no network.

var site = map[string]string{
	"SITE_REGISTRY":                 "registry.example",
	"SITE_DB_HOST":                  "db.example",
	"SITE_WOW_FOREVER_LIVE_ADDRESS": "192.0.2.1",
}

func deployment(image, init string) *value.Map {
	spec := value.NewMap("containers", []any{value.NewMap("name", "world", "image", image)})
	if init != "" {
		spec.Set("initContainers", []any{value.NewMap("name", "wait", "image", init)})
	}
	return value.NewMap(
		"apiVersion",
		"apps/v1",
		"kind",
		"Deployment",
		"metadata",
		value.NewMap("name", "world-normal", "namespace", "g"),
		"spec",
		value.NewMap("template", value.NewMap("spec", spec)),
	)
}

func configmap(data ...any) *value.Map {
	return value.NewMap(
		"apiVersion",
		"v1",
		"kind",
		"ConfigMap",
		"metadata",
		value.NewMap("name", "forever-env-normal", "namespace", "g"),
		"data",
		value.NewMap(data...),
	)
}

func overlay(t *testing.T, objects []*value.Map, base string, s map[string]string, kept map[string]any) *value.Map {
	t.Helper()
	out, err := Overlay(objects, base, s, kept)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func patchAt(t *testing.T, out *value.Map, i int) *value.Map {
	t.Helper()
	p, ok := out.List("patches")[i].(*value.Map)
	if !ok {
		t.Fatalf("patch %d is not a mapping", i)
	}
	return p
}

// ops reads a patch's YAML back, as the Python test read it through yq.
func ops(t *testing.T, patch *value.Map) []any {
	t.Helper()
	doc, err := value.Document([]byte(patch.String("patch")))
	if err != nil {
		t.Fatal(err)
	}
	list, ok := doc.([]any)
	if !ok {
		t.Fatalf("patch is not a list: %s", patch.String("patch"))
	}
	return list
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := value.JSON(got), value.JSON(want); g != w {
		t.Errorf("%s:\n got  %s\n want %s", what, g, w)
	}
}

func TestAServerImageTakesTheKeptVersionAndTheSiteRegistry(t *testing.T) {
	out := overlay(t, []*value.Map{deployment("SITE_REGISTRY/forever-worldserver:v1.0.0-rc.1", "")}, "../../x", site,
		map[string]any{"SITE_REGISTRY/forever-worldserver": "v1.0.0-rc.4"})
	same(t, "images", out.List("images"), []any{value.NewMap("name", "SITE_REGISTRY/forever-worldserver",
		"newName", "registry.example/forever-worldserver", "newTag", "v1.0.0-rc.4")})
	if out.Has("patches") {
		t.Error("an image is not a patch")
	}
}

// The bot bridge and the login's bnetserver have versions of their own: their versions.env's (BOT_BRIDGE_TAG,
// BNETSERVER_TAG), which the base renders, never one Kargo kept.
func TestTheBotBridgeAndTheBnetserverFollowVersionsEnvNotAKeptVersion(t *testing.T) {
	for _, image := range []string{"SITE_REGISTRY/forever-bot-bridge", "SITE_REGISTRY/forever-bnetserver"} {
		out := overlay(t, []*value.Map{deployment(image+":v1.0.0", "")}, "../../x", site,
			map[string]any{image: "v0.1.45"})
		same(t, image+" newTag", value.AsMap(out.List("images")[0]).String("newTag"), "v1.0.0")
	}
}

// An overlay Kargo wrote before the world server's image was renamed names forever-trinitycore: its version is the
// world server's (the same tags were copied to forever-worldserver).
func TestTheOldWorldServerImagesKeptVersionCarriesOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kustomization.yaml")
	write(t, path, "images:\n"+
		"  - { name: SITE_REGISTRY/forever-bot-bridge, newName: r/forever-bot-bridge, newTag: v0.1.46-rc.2 }\n"+
		"  - { name: SITE_REGISTRY/forever-trinitycore, newName: r/forever-trinitycore, newTag: v0.1.46-rc.2 }\n")
	kept, err := KeptTags(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{
		"SITE_REGISTRY/forever-bot-bridge": "v0.1.46-rc.2", "SITE_REGISTRY/forever-worldserver": "v0.1.46-rc.2",
	}; !maps.Equal(kept, want) {
		t.Errorf("kept %v, want %v", kept, want)
	}
	out := overlay(t, []*value.Map{deployment("SITE_REGISTRY/forever-worldserver:v0.1.45", "")}, "../../x", site, kept)
	same(t, "newTag", value.AsMap(out.List("images")[0]).String("newTag"), "v0.1.46-rc.2")
}

func TestOtherImagesFollowTheCommitNotAKeptVersion(t *testing.T) {
	out := overlay(t, []*value.Map{deployment("SITE_REGISTRY/forever-web:v2.0.0", "")}, "../../x", site,
		map[string]any{"SITE_REGISTRY/forever-web": "v1.0.0"})
	same(t, "newTag", value.AsMap(out.List("images")[0]).String("newTag"), "v2.0.0")
}

func TestAnInitContainerImageIsAnImageToo(t *testing.T) {
	out := overlay(
		t,
		[]*value.Map{deployment("SITE_REGISTRY/forever-worldserver:a", "SITE_REGISTRY/forever-worldserver:a")},
		"../../x",
		site,
		nil,
	)
	if n := len(out.List("images")); n != 1 {
		t.Errorf("%d images, want 1", n)
	}
}

func TestEveryOtherTokenIsAPatchThatTestsForItFirst(t *testing.T) {
	out := overlay(
		t,
		[]*value.Map{configmap("DB_HOST", "SITE_DB_HOST", "ADDR", "tcp:SITE_DB_HOST:3306", "PLAIN", "x")},
		"../../x",
		site,
		nil,
	)
	p := patchAt(t, out, 0)
	same(t, "target", p.Map("target"), value.NewMap("kind", "ConfigMap", "name", "forever-env-normal", "namespace", "g"))
	same(t, "ops", ops(t, p), []any{
		value.NewMap("op", "test", "path", "/data/DB_HOST", "value", "SITE_DB_HOST"),
		value.NewMap("op", "replace", "path", "/data/DB_HOST", "value", "db.example"),
		value.NewMap("op", "test", "path", "/data/ADDR", "value", "tcp:SITE_DB_HOST:3306"),
		value.NewMap("op", "replace", "path", "/data/ADDR", "value", "tcp:db.example:3306"),
	})
}

func TestAKeyWithASlashIsEscapedInThePointer(t *testing.T) {
	obj := value.NewMap(
		"kind",
		"Service",
		"apiVersion",
		"v1",
		"metadata",
		value.NewMap("name", "s", "annotations", value.NewMap("a.io/eip", "SITE_DB_HOST")),
	)
	o := ops(t, patchAt(t, overlay(t, []*value.Map{obj}, ".", site, nil), 0))
	same(t, "path", value.AsMap(o[0]).String("path"), "/metadata/annotations/a.io~1eip")
}

func TestAJobIsLeftOut(t *testing.T) {
	job := value.NewMap(
		"apiVersion",
		"batch/v1",
		"kind",
		"Job",
		"metadata",
		value.NewMap("name", "game-data-sync", "namespace", "g"),
		"spec",
		value.NewMap("x", "SITE_DB_HOST"),
	)
	patches := overlay(t, []*value.Map{job}, ".", site, nil).List("patches")
	if len(patches) != 1 {
		t.Fatalf("%d patches, want 1", len(patches))
	}
	if !strings.Contains(value.AsMap(patches[0]).String("patch"), "$patch: delete") {
		t.Errorf("not a delete: %s", value.JSON(patches[0]))
	}
}

func TestAValueMissingFromSiteEnvIsRefused(t *testing.T) {
	_, err := Overlay([]*value.Map{configmap("B", "SITE_DATA_BUCKET")}, ".", site, nil)
	var r *RefusedError
	if !errors.As(err, &r) || !strings.Contains(r.Msg, "SITE_DATA_BUCKET") {
		t.Errorf("got %v, want a refusal naming SITE_DATA_BUCKET", err)
	}
}

func TestOneNameInTwoNamespacesIsPatchedInEachAlone(t *testing.T) {
	roles := make([]*value.Map, 0, 2)
	for _, ns := range []string{"a", "b"} {
		roles = append(
			roles,
			value.NewMap(
				"apiVersion",
				"v1",
				"kind",
				"Role",
				"metadata",
				value.NewMap("name", "admin", "namespace", ns),
				"x",
				"SITE_DB_HOST",
			),
		)
	}
	out := overlay(t, roles, ".", site, nil)
	same(t, "targets", []any{patchAt(t, out, 0).Map("target"), patchAt(t, out, 1).Map("target")}, []any{
		value.NewMap(
			"kind",
			"Role",
			"name",
			"admin",
			"namespace",
			"a",
		),
		value.NewMap("kind", "Role", "name", "admin", "namespace", "b"),
	})
	if out.Has("namespace") {
		t.Error("two namespaces, yet the namespace field is set")
	}
}

func TestAnAppInOneTokenNamespaceTakesItFromTheNamespaceField(t *testing.T) {
	s := maps.Clone(site)
	s["SITE_LOGIN_NAMESPACE"] = "acme-login"
	binding := value.NewMap(
		"apiVersion",
		"v1",
		"kind",
		"RoleBinding",
		"metadata",
		value.NewMap("name", "web", "namespace", "SITE_LOGIN_NAMESPACE"),
		"subjects",
		[]any{value.NewMap("kind", "ServiceAccount", "name", "web", "namespace", "SITE_LOGIN_NAMESPACE")},
	)
	env := configmap("DB_HOST", "SITE_DB_HOST")
	env.Set("metadata", value.NewMap("name", "env", "namespace", "SITE_LOGIN_NAMESPACE"))
	out := overlay(t, []*value.Map{binding, env}, ".", s, nil)
	same(t, "namespace", out.String("namespace"), "acme-login")
	// the binding needs no patch at all; the ConfigMap's is for its data alone, found without a namespace
	if n := len(out.List("patches")); n != 1 {
		t.Fatalf("%d patches, want 1", n)
	}
	same(t, "target", patchAt(t, out, 0).Map("target"), value.NewMap("kind", "ConfigMap", "name", "env"))
	paths := make([]any, 0, 4)
	for _, o := range ops(t, patchAt(t, out, 0)) {
		paths = append(paths, value.AsMap(o).String("path"))
	}
	same(t, "paths", paths, []any{"/data/DB_HOST", "/data/DB_HOST"})
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSiteEnvWinsOverTheDefaults(t *testing.T) {
	d := t.TempDir()
	siteDir, root := filepath.Join(d, "site"), filepath.Join(d, "repo")
	write(
		t,
		filepath.Join(root, "site.defaults.env"),
		"# names\nSITE_LOGIN_NAMESPACE=default-login\nSITE_LIVE_GROUP=default-live\n",
	)
	write(t, filepath.Join(siteDir, "site.env"), "SITE_LIVE_GROUP=acme-live\nSITE_DB_HOST=db.example\n")
	got, err := SiteValues(siteDir, root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"SITE_LOGIN_NAMESPACE": "default-login",
		"SITE_LIVE_GROUP":      "acme-live",
		"SITE_DB_HOST":         "db.example",
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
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

func TestThisReposDefaultsAreItsOwnNames(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "site.env"), "")
	names, err := SiteValues(d, root(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"SITE_LOGIN_NAMESPACE": "wow-forever-login", "SITE_LIVE_GROUP": "wow-forever-live",
		"SITE_PTR_GROUP": "wow-forever-ptr", "SITE_LTR_GROUP": "wow-forever-ltr",
	}
	for k, v := range want {
		if names[k] != v {
			t.Errorf("%s=%q, want %q", k, names[k], v)
		}
	}
}

func TestWhichStageMovesWhichApp(t *testing.T) {
	for app, want := range map[string]string{
		"wow-forever-ptr-normal": "ptr", "wow-forever-live-pvp": "live",
		"login": "", // one login for every group, live and PTR: it moves with BNETSERVER_TAG
		"web":   "", "bots": "",
		"admin": "", // the website's image: it moves with WEB_TAG
	} {
		if got := StageOf(app); got != want {
			t.Errorf("StageOf(%q) = %q, want %q", app, got, want)
		}
	}
}

func kinds(objects []any) map[string]*value.Map {
	out := map[string]*value.Map{}
	for _, o := range objects {
		m := value.AsMap(o)
		key := m.String("kind")
		if key == "Stage" || key == "Warehouse" {
			key += "/" + m.Map("metadata").String("name")
		}
		out[key] = m
	}
	return out
}

func TestFreightIsTheWorldServerAlonePTRTakesRCsAndLiveFinalVersions(t *testing.T) {
	made, err := Kargo(Stages{
		"ptr":  {"a-ptr-n": {"SITE_REGISTRY/forever-worldserver"}},
		"live": {"a-live-n": {"SITE_REGISTRY/forever-worldserver"}},
	}, "https://git.example/site.git", "registry.example")
	if err != nil {
		t.Fatal(err)
	}
	k := kinds(made)
	for _, w := range []string{"Warehouse/server", "Warehouse/server-rc"} {
		spec := k[w].Map("spec")
		subs := spec.List("subscriptions")
		if len(subs) != 1 {
			t.Fatalf("%s: %d subscriptions, want the world server's alone", w, len(subs))
		}
		same(t, w+" image", value.AsMap(subs[0]).Map("image").String("repoURL"), "registry.example/forever-worldserver")
		if spec.Has("freightCreationCriteria") {
			t.Errorf("%s: a freight creation criterion with one image", w)
		}
	}
	for _, stage := range []string{"ptr", "live"} {
		for _, step := range k["Stage/"+stage].Map("spec").Map("promotionTemplate").Map("spec").List("steps") {
			s := value.AsMap(step)
			if s.String("uses") != "kustomize-set-image" {
				continue
			}
			same(t, stage+"'s images", s.Map("config").List("images"), []any{value.NewMap(
				"image", "SITE_REGISTRY/forever-worldserver", "newName", "registry.example/forever-worldserver",
				"tag", "${{ imageFrom('registry.example/forever-worldserver').Tag }}",
			)})
		}
	}
	tags := func(w string) (string, []any) {
		sub := value.AsMap(k[w].Map("spec").List("subscriptions")[0]).Map("image")
		return sub.String("constraint"), sub.List("allowTagsRegexes")
	}
	c, re := tags("Warehouse/server")
	same(t, "live's constraint", c, ">=0.1.0")
	same(t, "live's tags", re, []any{finalTags})
	c, re = tags("Warehouse/server-rc")
	same(t, "ptr's constraint", c, rcFloor)
	floor, err := semver.NewConstraint(rcFloor)
	if err != nil {
		t.Fatal(err)
	}
	for v, want := range map[string]bool{"0.1.44-rc.7": false, "0.1.46": false, "0.1.47-rc.1": true, "0.1.47-rc.12": true, "0.2.0-rc.1": true} {
		if got := floor.Check(semver.MustParse(v)); got != want {
			t.Errorf("%s within %s: %v, want %v", v, rcFloor, got, want)
		}
	}
	same(t, "ptr's tags", re, []any{rcTags})
	for tag, want := range map[string][2]bool{
		"v0.1.46": {true, false}, "v0.1.46-rc.1": {false, true}, "v0.1.46-rc.12": {false, true},
		"main-abc1234": {false, false}, "pr-3-abc1234": {false, false}, "v0.1.46-rc": {false, false},
	} {
		got := [2]bool{regexp.MustCompile(finalTags).MatchString(tag), regexp.MustCompile(rcTags).MatchString(tag)}
		if got != want {
			t.Errorf("%s: final, rc = %v, want %v", tag, got, want)
		}
	}
	requested := func(stage string) *value.Map {
		return value.AsMap(k["Stage/"+stage].Map("spec").List("requestedFreight")[0])
	}
	same(t, "live's origin", requested("live").Map("origin").String("name"), "server")
	same(t, "live's sources", requested("live").Map("sources"), value.NewMap("direct", true))
	same(t, "ptr's origin", requested("ptr").Map("origin").String("name"), "server-rc")
	same(t, "ptr's sources", requested("ptr").Map("sources"), value.NewMap("direct", true))
	same(t, "policies", k["ProjectConfig"].Map("spec").List("promotionPolicies"),
		[]any{value.NewMap("stageSelector", value.NewMap("name", "ptr"), "autoPromotionEnabled", true)})
}

func TestWithoutAPTRThereIsNoRCWarehouseAndNothingIsAutomatic(t *testing.T) {
	made, err := Kargo(Stages{"live": {"a-live-n": {"SITE_REGISTRY/forever-worldserver"}}}, "u", "r")
	if err != nil {
		t.Fatal(err)
	}
	k := kinds(made)
	if _, ok := k["ProjectConfig"]; ok {
		t.Error("a ProjectConfig without a ptr stage")
	}
	if _, ok := k["Warehouse/server-rc"]; ok {
		t.Error("an rc warehouse without a ptr stage")
	}
	same(
		t,
		"sources",
		value.AsMap(k["Stage/live"].Map("spec").List("requestedFreight")[0]).Map("sources"),
		value.NewMap("direct", true),
	)
}

func TestAnApplicationNeverSyncsByItselfAndLeavesAStoppedServerStopped(t *testing.T) {
	app := Application("wow-forever-live-normal", "wow-forever-live", "u", "live")
	spec := app.Map("spec")
	if spec.Map("syncPolicy").Has("automated") {
		t.Error("automated sync")
	}
	if !slices.Contains(spec.Map("syncPolicy").List("syncOptions"), any("RespectIgnoreDifferences=true")) {
		t.Error("no RespectIgnoreDifferences")
	}
	same(t, "pointers", value.AsMap(spec.List("ignoreDifferences")[0]).List("jsonPointers"), []any{"/spec/replicas"})
	same(
		t,
		"annotations",
		app.Map("metadata").Map("annotations"),
		value.NewMap("kargo.akuity.io/authorized-stage", "forever-releases:live"),
	)
}

func names(apps []App) map[string]string {
	out := map[string]string{}
	for _, a := range apps {
		out[a.Name] = a.Path
	}
	return out
}

func TestAStubRealmIsNotAnApp(t *testing.T) {
	r := t.TempDir()
	for realm, env := range map[string]string{"wow-x-live/normal": "ENABLED=1\n", "wow-x-live/pvp": "ENABLED=0\n", "wow-x-ltr/normal": "CLUSTER=local\n"} {
		write(t, filepath.Join(r, "realms", realm, "realm.env"), env)
	}
	apps, err := Apps(filepath.Join(r, "realms"), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := names(apps)
	if _, ok := found["wow-x-live-normal"]; !ok {
		t.Error("wow-x-live-normal is not an app")
	}
	for _, not := range []string{"wow-x-live-pvp", "wow-x-ltr", "wow-x-ltr-normal"} {
		if _, ok := found[not]; ok {
			t.Errorf("%s is an app", not)
		}
	}
	same(t, "group's path", found["wow-x-live"], "bases/wow-x-live")
}

// The apps that follow from the realm list build on the site's own bases; the rest on this repo's kustomizations, as
// the submodule holds them.
func TestWhereEachAppsBaseIs(t *testing.T) {
	r := t.TempDir()
	write(t, filepath.Join(r, "g/normal/realm.env"), "WORLD_PORT=8085\n")
	apps, err := Apps(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []App{
		{Name: "login", Path: "bases/login"},
		{Name: "web", Path: "ForeverDeploy/k8s/web"},
		{Name: "bots", Path: "bases/bots"},
		{Name: "admin", Path: "ForeverDeploy/k8s/admin"},
		{Name: "g", Path: "bases/g"},
		{Name: "g-normal", Path: "bases/g/normal", Realm: true},
	}
	if !slices.Equal(apps, want) {
		t.Errorf("apps\n got  %+v\n want %+v", apps, want)
	}
}

func TestARealmGetsItsSiteSettingsMadeOnceAndNamedInItsOverlay(t *testing.T) {
	objects := []*value.Map{
		configmap(),
		value.NewMap("kind", "ConfigMap", "metadata", value.NewMap("name", "overrides-normal", "namespace", "g")),
		value.NewMap("kind", "ConfigMap", "metadata", value.NewMap("name", "versions-normal-x", "namespace", "g")),
	}
	s := t.TempDir()
	made, paths := SettingsFiles(s, "g-normal", objects)
	same(t, "paths", paths, []any{
		value.NewMap(
			"path",
			"../../../settings/g-normal/forever-env.yaml",
		),
		value.NewMap("path", "../../../settings/g-normal/overrides.yaml"),
	})
	env := made[0]
	if env.Path != filepath.Join(s, "settings/g-normal/forever-env.yaml") || !env.Make {
		t.Fatalf("first file %+v", env)
	}
	for _, want := range []string{"name: forever-env-normal", "namespace: g", "data: {}"} {
		if !strings.Contains(env.Text, want) {
			t.Errorf("forever-env.yaml lacks %q:\n%s", want, env.Text)
		}
	}
	write(t, filepath.Join(s, "settings/g-normal/forever-env.yaml"), "changed by someone")
	made, _ = SettingsFiles(s, "g-normal", objects)
	if made[0].Make {
		t.Error("an existing file is never rewritten")
	}
}

func TestTheAdminPageBehindCloudFrontIsAnAppOnlyWhereTheSiteHasIt(t *testing.T) {
	r := filepath.Join(root(t), "realms")
	for _, s := range []map[string]string{{"SITE_REGISTRY": "r"}, {"SITE_ADMIN_ALB_SG": ""}} {
		apps, err := Apps(r, s)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := names(apps)["admin-edge"]; ok {
			t.Errorf("admin-edge with %v", s)
		}
	}
	apps, err := Apps(r, map[string]string{"SITE_ADMIN_ALB_SG": "sg-1"})
	if err != nil {
		t.Fatal(err)
	}
	same(t, "admin-edge", names(apps)["admin-edge"], "ForeverDeploy/k8s/admin-edge")
}

// This repo's example realm list: one group, one realm, and the stub left out.
func TestThisReposExampleApps(t *testing.T) {
	apps, err := Apps(filepath.Join(root(t), "realms"), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := names(apps)
	if len(found) != 6 {
		t.Errorf("apps %v, want the four and the example's group and realm", found)
	}
	for _, want := range []string{"login", "web", "bots", "admin", "wow-forever-live", "wow-forever-live-normal"} {
		if _, ok := found[want]; !ok {
			t.Errorf("%s is not an app", want)
		}
	}
	for a := range found {
		if strings.Contains(a, "ltr") {
			t.Errorf("%s: the LTR is local only", a)
		}
	}
}

func TestGitHubURLs(t *testing.T) {
	for _, url := range []string{"git@github.com:me/Site.git", "https://github.com/me/Site", "https://github.com/me/Site.git\n"} {
		if got, err := GitHub(url); err != nil || got != "me/Site" {
			t.Errorf("GitHub(%q) = %q, %v", url, got, err)
		}
	}
	var r *RefusedError
	if _, err := GitHub("https://gitlab.com/me/Site.git"); !errors.As(err, &r) {
		t.Errorf("a GitLab URL: %v", err)
	}
}
