// Package gitops writes what Argo CD and Kargo read into a private site repo (README, "Deploying with Argo CD and
// Kargo"), and checks it.
//
// An overlay is one of this repo's kustomizations, from the submodule, plus the site's values for its SITE_* tokens.
// Each value is a patch that first tests for the token: a patch that no longer fits fails the build instead of
// writing to the wrong field.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realms"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

var (
	token = regexp.MustCompile(`SITE_[A-Z_]+`)
	// a realm group that gets a server build before the others
	ptr = regexp.MustCompile(`-ptr$`)
	// a pointer to a container's image
	imagePointer = regexp.MustCompile(`/(initContainers|containers)/\d+/image$`)
	// a pointer the namespace field moves, when an app takes its namespace from it
	namespacePointer = regexp.MustCompile(`^(?:/metadata/namespace|/subjects/\d+/namespace)$`)
	githubURL        = regexp.MustCompile(`github\.com[:/]([^/]+/[^/]+?)(?:\.git)?$`)
	serverTag        = regexp.MustCompile(`(/` + WorldServerImage + `):[^\s"]+`)
)

// WorldServerImage is the one image Kargo moves: the world server, at ForeverCore's release tags. The login server
// (forever-bnetserver, BNETSERVER_TAG) and the bot bridge (forever-bot-bridge, a realm's BOT_BRIDGE_TAG) have versions
// of their own, which their versions.env pin and `make gitops` writes.
const WorldServerImage = "forever-worldserver"

// oldWorldServerImage is the world server's image before it was renamed, with the same tags: an overlay Kargo wrote
// then names it, and its version carries over to WorldServerImage.
const oldWorldServerImage = "forever-trinitycore"

const (
	// Project is the Kargo project, its namespace and the Argo CD project (not "forever": the old layout's namespace).
	Project = "forever-releases"
	// Submodule is where the site repo holds this repo: kustomize reads files outside a base (versions.env) only
	// from a local one.
	Submodule = "gitops/ForeverDeploy"
	// Header opens every file Write writes.
	Header = "# Written by ForeverDeploy `forever gitops`: change site.env or ForeverDeploy and run it again.\n"
)

// RefusedError is an error said to the person running it, in one sentence.
type RefusedError struct{ Msg string }

func (r *RefusedError) Error() string { return r.Msg }

func refuse(format string, args ...any) error { return &RefusedError{fmt.Sprintf(format, args...)} }

// Run runs a program in dir and returns what it printed; a failure says the program and the end of its stderr.
func Run(dir, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), args[0], args[1:]...)
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return "", err
		}
		said := []rune(strings.TrimSpace(errOut.String()))
		if len(said) > 800 {
			said = said[len(said)-800:]
		}
		return "", refuse("%s: %s", strings.Join(args[:min(3, len(args))], " "), string(said))
	}
	return out.String(), nil
}

// SiteValues are site.env over site.defaults.env (the names a site may choose), as the Makefile reads them.
func SiteValues(siteDir, root string) (map[string]string, error) {
	out := map[string]string{}
	defaults := filepath.Join(root, "site.defaults.env")
	if _, err := os.Stat(defaults); err == nil {
		d, err := repo.ReadEnv(defaults)
		if err != nil {
			return nil, err
		}
		for k, v := range d {
			out[k] = v
		}
	}
	site, err := repo.ReadEnv(filepath.Join(siteDir, "site.env"))
	if err != nil {
		return nil, err
	}
	for k, v := range site {
		out[k] = v
	}
	return out, repo.FillDerived(root, out)
}

// Render is the objects a kustomization gives, as `make` renders it.
func Render(path string) ([]*value.Map, error) {
	text, err := Run("", "", "kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone", path)
	if err != nil {
		return nil, err
	}
	docs, err := value.Documents([]byte(text))
	if err != nil {
		return nil, err
	}
	out := make([]*value.Map, 0, len(docs))
	for _, d := range docs {
		m, ok := d.(*value.Map)
		if !ok {
			return nil, fmt.Errorf("%s renders something that is not an object: %s", path, value.JSON(d))
		}
		out = append(out, m)
	}
	return out, nil
}

// toYAML is a value as Kargo writes it (yq -P -c's style).
func toYAML(v any) string {
	text, err := value.YAML(v)
	if err != nil {
		panic(err) // only ever given strings, numbers, booleans, mappings and lists
	}
	return text
}

// Fill puts the site's values in for the SITE_* tokens in text; a token the site has no value for is refused.
func Fill(text string, site map[string]string) (string, error) {
	var missing []string
	for _, t := range token.FindAllString(text, -1) {
		if site[t] == "" && !slices.Contains(missing, t) {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return "", refuse("site.env is missing: %s", strings.Join(missing, " "))
	}
	return token.ReplaceAllStringFunc(text, func(t string) string { return site[t] }), nil
}

type pointed struct{ path, text string }

// strings is every string in an object, with its JSON pointer.
func stringsIn(v any, path string, out *[]pointed) {
	switch x := v.(type) {
	case string:
		*out = append(*out, pointed{path, x})
	case *value.Map:
		for _, k := range x.Keys() {
			child, _ := x.Get(k)
			stringsIn(child, path+"/"+strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1"), out)
		}
	case []any:
		for i, child := range x {
			stringsIn(child, fmt.Sprintf("%s/%d", path, i), out)
		}
	}
}

func splitImage(image string) (name, tag string) {
	i := strings.LastIndex(image, ":")
	if i < 0 {
		return "", image
	}
	return image[:i], image[i+1:]
}

func isServer(name string) bool { return strings.HasSuffix(name, "/"+WorldServerImage) }

// App is one Argo CD application: its name, its base (the kustomization its overlay builds on, relative to the site
// repo's gitops/), and whether it is a realm's world server.
type App struct {
	Name, Path string
	Realm      bool
}

// Bases is where, in the site repo's gitops/, the kustomizations that follow from the realm list are written: each
// realm group's and realm's, the login's and the bots' (`forever realms`).
const Bases = "bases"

// deployed is a kustomization of this repo, as the site repo's submodule holds it.
func deployed(path string) string { return filepath.Base(Submodule) + "/" + path }

// Apps are the apps of a realm list. Stubs (ENABLED=0) and realms for a local cluster (CLUSTER=local, the LTR) are
// left out, as `make` leaves them out on any cluster but kind-forever. admin-edge (the admin page behind CloudFront)
// only for a site that has it (SITE_ADMIN_ALB_SG).
func Apps(realmsDir string, site map[string]string) ([]App, error) {
	found := []App{
		{Name: "login", Path: Bases + "/login"},
		{Name: "web", Path: deployed("k8s/web")},
		{Name: "bots", Path: Bases + "/bots"},
		{Name: "admin", Path: deployed("k8s/admin")},
	}
	if site["SITE_ADMIN_ALB_SG"] != "" {
		found = append(found, App{Name: "admin-edge", Path: deployed("k8s/admin-edge")})
	}
	add := func(a App) {
		for i := range found {
			if found[i].Name == a.Name {
				found[i].Path = a.Path
				return
			}
		}
		found = append(found, a)
	}
	for _, env := range repo.Glob(filepath.Join(realmsDir, "*", "*", "realm.env")) {
		settings, err := repo.ReadEnv(env)
		if err != nil {
			return nil, err
		}
		if settings["ENABLED"] == "0" || settings["CLUSTER"] == "local" {
			continue
		}
		parts := repo.Parts(env, 3)
		group, ruleset := parts[0], parts[1]
		add(App{Name: group, Path: Bases + "/" + group})
		add(App{Name: group + "-" + ruleset, Path: Bases + "/" + group + "/" + ruleset, Realm: true})
	}
	return found, nil
}

func namespaceOf(o *value.Map) string { return o.Map("metadata").String("namespace") }

// tokenNamespace is the one namespace every namespaced object of an app sits in, when that is a token
// (SITE_LOGIN_NAMESPACE); else "".
func tokenNamespace(objects []*value.Map) string {
	spaces := map[string]bool{}
	for _, o := range objects {
		if ns := namespaceOf(o); ns != "" {
			spaces[ns] = true
		}
	}
	if len(spaces) != 1 {
		return ""
	}
	for ns := range spaces {
		if loc := token.FindStringIndex(ns); len(loc) == 2 && loc[0] == 0 && loc[1] == len(ns) {
			return ns
		}
	}
	return ""
}

// jobDeletion is the patch that leaves a Job out: one-shots, run by hand (make realm-jobs, bots-jobs), are never part
// of a deploy.
func jobDeletion(obj *value.Map) *value.Map {
	meta := obj.Map("metadata")
	gone := value.NewMap()
	for _, k := range []string{"name", "namespace"} {
		if v, ok := meta.Get(k); ok {
			gone.Set(k, v)
		}
	}
	return value.NewMap("patch", toYAML(value.NewMap(
		"apiVersion", mustGet(obj, "apiVersion"), "kind", "Job", "metadata", gone, "$patch", "delete",
	)))
}

// objectOps are the patch operations for one object's tokens; its images go to images instead.
func objectOps(
	obj *value.Map,
	moved string,
	site map[string]string,
	kept map[string]any,
	images map[string]*value.Map,
) ([]any, error) {
	var ops []any
	var found []pointed
	stringsIn(obj, "", &found)
	for _, s := range found {
		if !token.MatchString(s.text) {
			continue
		}
		if moved != "" && s.text == moved && namespacePointer.MatchString(s.path) {
			continue
		}
		if imagePointer.MatchString(s.path) {
			name, tag := splitImage(s.text)
			newName, err := Fill(name, site)
			if err != nil {
				return nil, err
			}
			var newTag any = tag
			if t, ok := kept[name]; ok && isServer(name) {
				newTag = t
			}
			images[name] = value.NewMap("name", name, "newName", newName, "newTag", newTag)
			continue
		}
		filled, err := Fill(s.text, site)
		if err != nil {
			return nil, err
		}
		ops = append(ops, value.NewMap("op", "test", "path", s.path, "value", s.text),
			value.NewMap("op", "replace", "path", s.path, "value", filled))
	}
	return ops, nil
}

// Overlay is the kustomization for one app; kept: image -> tag, the world server versions Kargo put there.
func Overlay(objects []*value.Map, base string, site map[string]string, kept map[string]any) (*value.Map, error) {
	images := map[string]*value.Map{}
	var patches []any
	// An app whose objects all sit in one namespace that is a token (SITE_LOGIN_NAMESPACE) gets it from kustomize's
	// namespace field, as its base did, rather than from patches: the namespace transformer moves the ServiceAccount
	// subjects of its bindings along, which a patch cannot test for (kustomize holds such a subject at the base's own
	// original namespace until it writes the output).
	moved := tokenNamespace(objects)
	for _, obj := range objects {
		if obj.String("kind") == "Job" {
			patches = append(patches, jobDeletion(obj))
			continue
		}
		meta := obj.Map("metadata")
		// by namespace too: an app may hold one name in several namespaces (the admin page's Role in each realm group)
		target := value.NewMap("kind", mustGet(obj, "kind"), "name", mustGet(meta, "name"))
		if space := meta.String("namespace"); space != "" && moved == "" {
			target.Set("namespace", space)
		}
		ops, err := objectOps(obj, moved, site, kept, images)
		if err != nil {
			return nil, err
		}
		if len(ops) > 0 {
			patches = append(patches, value.NewMap("target", target, "patch", toYAML(ops)))
		}
	}
	out := value.NewMap("apiVersion", "kustomize.config.k8s.io/v1beta1", "kind", "Kustomization", "resources", []any{base})
	if moved != "" {
		ns, err := Fill(moved, site)
		if err != nil {
			return nil, err
		}
		out.Set("namespace", ns)
	}
	if len(images) > 0 {
		names := make([]string, 0, len(images))
		for n := range images {
			names = append(names, n)
		}
		sort.Strings(names)
		list := make([]any, 0, len(names))
		for _, n := range names {
			list = append(list, images[n])
		}
		out.Set("images", list)
	}
	if len(patches) > 0 {
		out.Set("patches", patches)
	}
	return out, nil
}

func mustGet(m *value.Map, key string) any {
	v, _ := m.Get(key)
	return v
}

// Setting is a file of a realm's own settings on the site: its path and, when it has to be made, its text.
type Setting struct {
	Path string
	Text string
	Make bool
}

// SettingsFiles are a realm's own settings on this site (the admin page's Settings tab changes them through pull
// requests): one ConfigMap patch each for its forever-env and its overrides, in the site repo's
// settings/<group>-<ruleset>/. Made empty when missing, and never rewritten, so the overlay can always name them.
// It returns them and the overlay's patch paths.
func SettingsFiles(siteDir, app string, objects []*value.Map) ([]Setting, []any) {
	var names []string
	spaces := map[string]any{}
	for _, o := range objects {
		if o.String("kind") != "ConfigMap" {
			continue
		}
		meta := o.Map("metadata")
		name := meta.String("name")
		if _, ok := spaces[name]; !ok {
			names = append(names, name)
		}
		ns, _ := meta.Get("namespace")
		spaces[name] = ns
	}
	var found []Setting
	var paths []any
	for _, b := range []struct{ base, kind string }{
		{"forever-env", "its environment, over realm.env"},
		{"overrides", "its worldserver.conf overrides, instead of overrides/worldserver.conf"},
	} {
		name := ""
		for _, n := range names {
			if strings.HasPrefix(n, b.base+"-") && strings.Count(n, "-") == strings.Count(b.base, "-")+1 {
				name = n
				break
			}
		}
		if name == "" {
			continue
		}
		path := filepath.Join(siteDir, "settings", app, b.base+".yaml")
		s := Setting{Path: path}
		if _, err := os.Stat(path); err != nil {
			s.Make = true
			s.Text = "# " + app + ": " + b.kind + " (ForeverDeploy realms/). Written by the admin page's Settings tab, or by hand; empty: nothing changed.\n" +
				toYAML(
					value.NewMap("apiVersion", "v1", "kind", "ConfigMap",
						"metadata", value.NewMap("name", name, "namespace", spaces[name]), "data", value.NewMap()),
				)
		}
		found = append(found, s)
		paths = append(paths, value.NewMap("path", "../../../settings/"+app+"/"+b.base+".yaml"))
	}
	return found, paths
}

// StageOf is the Kargo stage that moves an app's world server version; "" when it has none (its versions come with
// the commit: the login's bnetserver is BNETSERVER_TAG, shared by live and PTR).
func StageOf(app string) string {
	switch app {
	case "web", "bots", "admin", "login":
		return ""
	}
	group := app
	if i := strings.LastIndex(app, "-"); i >= 0 {
		group = app[:i]
	}
	if ptr.MatchString(group) {
		return "ptr"
	}
	return "live"
}

// Application is the Argo CD application of an app.
func Application(app, namespace, repoURL, stage string) *value.Map {
	meta := value.NewMap("name", app, "namespace", "argocd")
	if stage != "" {
		meta.Set("annotations", value.NewMap("kargo.akuity.io/authorized-stage", Project+":"+stage))
	}
	return value.NewMap(
		"apiVersion", "argoproj.io/v1alpha1", "kind", "Application", "metadata", meta,
		"spec", value.NewMap(
			"project",
			Project,
			"source",
			value.NewMap("repoURL", repoURL, "targetRevision", "main", "path", "gitops/apps/"+app),
			"destination",
			value.NewMap("server", "https://kubernetes.default.svc", "namespace", namespace),
			// a server someone stopped stays stopped through a deploy
			"ignoreDifferences",
			[]any{value.NewMap("group", "apps", "kind", "Deployment", "jsonPointers", []any{"/spec/replicas"})},
			// no automated sync: a sync restarts servers and puts back what the website's admin pages changed
			"syncPolicy",
			value.NewMap("syncOptions", []any{"RespectIgnoreDifferences=true"}),
		),
	)
}

// ArgoCDProject is the Argo CD project the applications are in.
func ArgoCDProject(repoURL string) *value.Map {
	return value.NewMap(
		"apiVersion",
		"argoproj.io/v1alpha1",
		"kind",
		"AppProject",
		"metadata",
		value.NewMap("name", Project, "namespace", "argocd"),
		"spec",
		value.NewMap(
			"sourceRepos", []any{repoURL},
			"destinations", []any{value.NewMap("server", "https://kubernetes.default.svc", "namespace", "*")},
			"clusterResourceWhitelist", []any{value.NewMap("group", "*", "kind", "*")},
		),
	)
}

// The Kargo stages.
const (
	stagePTR  = "ptr"
	stageLive = "live"
)

// Stages are the apps each Kargo stage moves: stage -> app -> the world server image names in its overlay.
type Stages map[string]map[string][]string

// promotionSteps are a stage's promotion: set each app's world server image, commit, push, and have Argo CD sync them.
func promotionSteps(stage string, uses map[string][]string, repoURL, registry string) ([]any, error) {
	reg := map[string]string{"SITE_REGISTRY": registry}
	out := []any{value.NewMap("uses", "git-clone", "config", value.NewMap("repoURL", repoURL,
		"checkout", []any{value.NewMap("branch", "main", "path", "./site")}))}
	apps := make([]string, 0, len(uses))
	for a := range uses {
		apps = append(apps, a)
	}
	sort.Strings(apps)
	for _, app := range apps {
		images := make([]any, 0, len(uses[app]))
		for _, name := range uses[app] {
			filled, err := Fill(name, reg)
			if err != nil {
				return nil, err
			}
			images = append(images, value.NewMap("image", name, "newName", filled, "tag", "${{ imageFrom('"+filled+"').Tag }}"))
		}
		out = append(out, value.NewMap("uses", "kustomize-set-image",
			"config", value.NewMap("path", "./site/gitops/apps/"+app, "images", images)))
	}
	tag := "${{ imageFrom('" + registry + "/" + WorldServerImage + "').Tag }}"
	argo := make([]any, 0, len(apps))
	for _, app := range apps {
		argo = append(argo, value.NewMap("name", app))
	}
	return append(out,
		value.NewMap("uses", "git-commit", "config", value.NewMap("path", "./site", "message", stage+": server "+tag)),
		value.NewMap("uses", "git-push", "config", value.NewMap("path", "./site")),
		value.NewMap("uses", "argocd-update", "config", value.NewMap("apps", argo)),
	), nil
}

// Release tags: PTR runs ForeverCore's release candidates and live its final versions, which promote.yml there tags on
// the images PTR ran.
const (
	finalTags = `^v\d+\.\d+\.\d+$`
	rcTags    = `^v\d+\.\d+\.\d+-rc\.\d+$`
	// warehouseRC is PTR's warehouse; live's is "server", which made every freight before PTR ran rcs.
	warehouseLive = "server"
	warehouseRC   = "server-rc"
	// rcFloor is the first release candidate PTR may take: ForeverCore's rcs before 0.1.47 (v0.1.44-rc.*) predate
	// rc-on-PTR, and its 0.1.45 and 0.1.46 were finals, so an older rc on GHCR would be a downgrade.
	rcFloor = ">=0.1.47-0"
)

// Kargo is the Kargo project, its warehouses and its stages: live takes final versions from warehouse "server" and,
// when the site has a PTR, PTR takes release candidates from "server-rc". Freight is the world server image alone.
func Kargo(stages Stages, repoURL, registry string) ([]any, error) {
	warehouse := func(name, constraint, tags string) any {
		subscription := value.NewMap("image", value.NewMap("repoURL", registry+"/"+WorldServerImage,
			"imageSelectionStrategy", "SemVer", "constraint", constraint, "allowTagsRegexes", []any{tags},
			"discoveryLimit", int64(10)))
		return value.NewMap("apiVersion", "kargo.akuity.io/v1alpha1", "kind", "Warehouse",
			"metadata", value.NewMap("name", name, "namespace", Project),
			"spec", value.NewMap("subscriptions", []any{subscription}))
	}
	out := []any{
		value.NewMap("apiVersion", "kargo.akuity.io/v1alpha1", "kind", "Project", "metadata", value.NewMap("name", Project)),
		// a constraint without a prerelease skips release candidates
		warehouse(warehouseLive, ">=0.1.0", finalTags),
	}
	_, hasPTR := stages[stagePTR]
	if hasPTR {
		// -0: a constraint with a prerelease takes release candidates
		out = append(
			out,
			warehouse(warehouseRC, rcFloor, rcTags),
			value.NewMap("apiVersion", "kargo.akuity.io/v1alpha1", "kind", "ProjectConfig",
				"metadata", value.NewMap("name", Project, "namespace", Project),
				"spec", value.NewMap("promotionPolicies", []any{value.NewMap(
					"stageSelector", value.NewMap("name", stagePTR), "autoPromotionEnabled", true,
				)})),
		)
	}
	for _, stage := range []string{stagePTR, stageLive} {
		uses, ok := stages[stage]
		if !ok {
			continue
		}
		// direct for both: live's final version is freight of its own, tagged on the images PTR ran as an rc
		sources := value.NewMap("direct", true)
		origin := warehouseLive
		if stage == stagePTR {
			origin = warehouseRC
		}
		steps, err := promotionSteps(stage, uses, repoURL, registry)
		if err != nil {
			return nil, err
		}
		out = append(out, value.NewMap("apiVersion", "kargo.akuity.io/v1alpha1", "kind", "Stage",
			"metadata", value.NewMap("name", stage, "namespace", Project),
			"spec", value.NewMap(
				"requestedFreight",
				[]any{value.NewMap("origin", value.NewMap("kind", "Warehouse", "name", origin), "sources", sources)},
				"promotionTemplate",
				value.NewMap("spec", value.NewMap("steps", steps)),
			)))
	}
	return out, nil
}

func documents(objects []any) string {
	parts := make([]string, 0, len(objects))
	for _, o := range objects {
		parts = append(parts, toYAML(o))
	}
	return Header + strings.Join(parts, "---\n")
}

func readYAML(path string) (*value.Map, error) {
	text, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	doc, err := value.Document(text)
	if err != nil {
		return nil, refuse("%s: %v", path, err)
	}
	return value.AsMap(doc), nil
}

// KeptTags are the versions an overlay already has: image name -> its newTag. The old world server image's
// (forever-trinitycore) is the world server's (forever-worldserver): the same tags were copied there.
func KeptTags(path string) (map[string]any, error) {
	out := map[string]any{}
	if _, err := os.Stat(path); err != nil {
		return out, nil //nolint:nilerr // no overlay yet: nothing kept
	}
	current, err := readYAML(path)
	if err != nil {
		return nil, err
	}
	for _, i := range current.List("images") {
		image := value.AsMap(i)
		if tag, ok := image.Get("newTag"); ok {
			out[image.String("name")] = tag
		}
	}
	for name, tag := range out {
		if base, found := strings.CutSuffix(name, "/"+oldWorldServerImage); found {
			if _, renamed := out[base+"/"+WorldServerImage]; !renamed {
				out[base+"/"+WorldServerImage] = tag
			}
			delete(out, name)
		}
	}
	return out, nil
}

// pin checks out this repo at ref as the site repo's submodule, which Argo CD checks out with it.
func pin(siteDir, url, ref string) (string, error) {
	tree := filepath.Join(siteDir, Submodule)
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		listed, lsErr := Run(siteDir, "", "git", "ls-files", Submodule)
		if lsErr != nil {
			return "", lsErr
		}
		if strings.TrimSpace(listed) != "" {
			_, err = Run(siteDir, "", "git", "submodule", "update", "-q", "--init", Submodule)
		} else {
			_, err = Run(siteDir, "", "git", "submodule", "--quiet", "add", url, Submodule)
		}
		if err != nil {
			return "", err
		}
	}
	if _, err := Run(tree, "", "git", "fetch", "-q", "origin"); err != nil {
		return "", err
	}
	if _, err := Run(tree, "", "git", "checkout", "-q", "--detach", ref); err != nil {
		return "", err
	}
	return tree, nil
}

// GitHub is a GitHub remote's owner/name.
func GitHub(url string) (string, error) {
	url = strings.TrimSpace(url)
	found := githubURL.FindStringSubmatch(url)
	if found == nil {
		return "", refuse("not a GitHub repository: %s", url)
	}
	return found[1], nil
}

// ExpandUser is os.path.expanduser for "~" and "~/...".
func ExpandUser(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}

type file struct{ path, text string }

// writing is one run of Write: what it has made so far.
type writing struct {
	site         map[string]string
	stages       Stages
	siteDir      string
	dir          string
	repoURL      string
	tree         string
	files        []file
	applications []any
}

func (w *writing) basesOptions(realmsDir string) realms.Options {
	return BasesOptions(w.siteDir, w.tree, realmsDir, w.site)
}

// BasesOptions are where the site repo's bases come from and go: its realm list, its gitops/bases/, and this repo as
// its submodule (tree) holds it.
func BasesOptions(siteDir, tree, realmsDir string, site map[string]string) realms.Options {
	return realms.Options{
		Realms: realmsDir, Out: filepath.Join(siteDir, "gitops", Bases), Root: tree, LiveGroup: site["SITE_LIVE_GROUP"],
	}
}

// stage is the Kargo stage that moves the app's world server image, and puts it in it; "" when it has none.
func (w *writing) stage(app string, k *value.Map) string {
	var servers []string
	for _, i := range k.List("images") {
		if name := value.AsMap(i).String("name"); isServer(name) {
			servers = append(servers, name)
		}
	}
	if len(servers) == 0 {
		return ""
	}
	stage := StageOf(app)
	if stage != "" {
		if w.stages[stage] == nil {
			w.stages[stage] = map[string][]string{}
		}
		w.stages[stage][app] = servers
	}
	return stage
}

// app makes one app's overlay (and a realm's settings files), and its Argo CD application.
func (w *writing) app(app App) error {
	objects, err := Render(filepath.Join(w.dir, app.Path))
	if err != nil {
		return err
	}
	target := filepath.Join(w.dir, "apps", app.Name, "kustomization.yaml")
	kept, err := KeptTags(target)
	if err != nil {
		return err
	}
	k, err := Overlay(objects, "../../"+app.Path, w.site, kept)
	if err != nil {
		return err
	}
	if app.Realm {
		made, paths := SettingsFiles(w.siteDir, app.Name, objects)
		for _, s := range made {
			if s.Make {
				w.files = append(w.files, file{s.Path, s.Text})
			}
		}
		k.Set("patches", append(k.List("patches"), paths...))
	}
	w.files = append(w.files, file{target, Header + toYAML(k)})
	stage := w.stage(app.Name, k)
	namespace := ""
	for _, o := range objects {
		if ns := namespaceOf(o); ns != "" {
			namespace = ns
			break
		}
	}
	if namespace == "" {
		return refuse("%s has no object in a namespace", app.Path)
	}
	if namespace, err = Fill(namespace, w.site); err != nil {
		return err
	}
	w.applications = append(w.applications, Application(app.Name, namespace, w.repoURL, stage))
	return nil
}

// repos are this repo's GitHub owner/name and the site repo's URL.
func repos(root, siteDir string) (this, siteURL string, err error) {
	origin, err := Run(root, "", "git", "remote", "get-url", "origin")
	if err != nil {
		return "", "", err
	}
	if this, err = GitHub(origin); err != nil {
		return "", "", err
	}
	siteOrigin, err := Run(siteDir, "", "git", "remote", "get-url", "origin")
	if err != nil {
		return "", "", err
	}
	siteRepo, err := GitHub(siteOrigin)
	if err != nil {
		return "", "", err
	}
	return this, "https://github.com/" + siteRepo + ".git", nil
}

// pushedCommit is ref's commit, which must be on a remote branch: Argo CD fetches it from there.
func pushedCommit(root, ref string) (string, error) {
	commit, err := Run(root, "", "git", "rev-parse", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	commit = strings.TrimSpace(commit)
	pushed, err := Run(root, "", "git", "branch", "-r", "--contains", commit)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(pushed) == "" {
		return "", refuse("%s is not pushed: Argo CD could not fetch it", commit[:min(7, len(commit))])
	}
	return commit, nil
}

// Write writes the site repo's gitops/: this repo at ref (a submodule), an overlay per app, the Argo CD applications
// and the Kargo project. World server versions already in the overlays are kept (Kargo moves those); everything else,
// the login's and the bot bridges' versions too, is written again from versions.env. It says each file it wrote.
func Write(root, siteDir, ref string, say func(string)) error {
	siteDir = ExpandUser(siteDir)
	commit, err := pushedCommit(root, ref)
	if err != nil {
		return err
	}
	this, repoURL, err := repos(root, siteDir)
	if err != nil {
		return err
	}
	w := &writing{siteDir: siteDir, dir: filepath.Join(siteDir, "gitops"), repoURL: repoURL, stages: Stages{}}
	if w.tree, err = pin(siteDir, "https://github.com/"+this+".git", commit); err != nil {
		return err
	}
	if w.site, err = SiteValues(siteDir, w.tree); err != nil {
		return err
	}
	// the kustomizations that follow from the site's realm list, which Argo CD cannot write for itself
	realmsDir, _ := repo.RealmList(siteDir, w.tree)
	bases, err := realms.Write(w.basesOptions(realmsDir))
	if err != nil {
		return err
	}
	for _, f := range bases {
		say(relTo(siteDir, f.Path))
	}
	apps, err := Apps(realmsDir, w.site)
	if err != nil {
		return err
	}
	for _, app := range apps {
		if appErr := w.app(app); appErr != nil {
			return appErr
		}
	}
	w.files = append(w.files, file{
		filepath.Join(w.dir, "argocd.yaml"), documents(append([]any{ArgoCDProject(repoURL)}, w.applications...)),
	})
	if _, ok := w.site["SITE_REGISTRY"]; !ok {
		return refuse("site.env is missing: SITE_REGISTRY")
	}
	kargo, err := Kargo(w.stages, repoURL, w.site["SITE_REGISTRY"])
	if err != nil {
		return err
	}
	w.files = append(w.files, file{filepath.Join(w.dir, "kargo.yaml"), documents(kargo)})
	written := map[string]bool{}
	for _, f := range w.files {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, []byte(f.text), 0o644); err != nil { //nolint:gosec // the site repo's own files
			return err
		}
		written[f.path] = true
		say(relTo(siteDir, f.path))
	}
	for _, old := range repo.Glob(filepath.Join(w.dir, "apps", "*", "kustomization.yaml")) {
		if !written[old] {
			say(relTo(siteDir, old) + " is not an app any more: delete it, then its Argo CD application")
		}
	}
	return nil
}

func relTo(base, path string) string {
	r, err := filepath.Rel(base, path)
	if err != nil {
		return path
	}
	return r
}

func untagged(text string) string { return serverTag.ReplaceAllString(text, "${1}:-") }

// asDeployed sorts objects by kind, namespace as deployed (a base's namespace may still be a token,
// SITE_LOGIN_NAMESPACE) and name, and gives each as sorted JSON, with fill run over it when filled is set.
func asDeployed(objects []*value.Map, site map[string]string, filled bool) ([]string, error) {
	keys := make(map[*value.Map][3]string, len(objects))
	for _, o := range objects {
		ns, err := Fill(namespaceOf(o), site)
		if err != nil {
			return nil, err
		}
		keys[o] = [3]string{o.String("kind"), ns, o.Map("metadata").String("name")}
	}
	sorted := slices.Clone(objects)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := keys[sorted[i]], keys[sorted[j]]
		return slices.Compare(a[:], b[:]) < 0
	})
	out := make([]string, 0, len(sorted))
	for _, o := range sorted {
		text := value.SortedJSON(o)
		if filled {
			var err error
			if text, err = Fill(text, site); err != nil {
				return nil, err
			}
		}
		out = append(out, untagged(text))
	}
	return out, nil
}

// checkOne renders one overlay and its base with the site's values: how many objects the overlay gives, and whether
// they are the base's.
func checkOne(path string, site map[string]string) (int, bool, error) {
	overlay, err := readYAML(path)
	if err != nil {
		return 0, false, err
	}
	resources := overlay.List("resources")
	var base string
	if len(resources) > 0 {
		if s, ok := resources[0].(string); ok {
			base = s
		}
	}
	if base == "" {
		return 0, false, refuse("%s names no base", path)
	}
	rendered, err := Render(filepath.Join(filepath.Dir(path), base))
	if err != nil {
		return 0, false, err
	}
	var made []*value.Map
	for _, o := range rendered {
		if o.String("kind") != "Job" {
			made = append(made, o)
		}
	}
	want, err := asDeployed(made, site, true)
	if err != nil {
		return 0, false, err
	}
	built, err := Render(filepath.Dir(path))
	if err != nil {
		return 0, false, err
	}
	have, err := asDeployed(built, site, false)
	if err != nil {
		return 0, false, err
	}
	return len(have), slices.Equal(want, have) && len(want) > 0, nil
}

// StaleVersions are the realms whose versions.env names another world server version than Kargo put in their overlay,
// one line each. Argo CD runs the overlay's, but `make realm-diff`, kind-compose and Forever Control read versions.env,
// so such a realm would go back to it there. Only the world server is compared (forever-worldserver): the bot bridge's
// version is BOT_BRIDGE_TAG's, which `make gitops` writes.
func StaleVersions(siteDir, realmsDir string, site map[string]string) ([]string, error) {
	apps, err := Apps(realmsDir, site)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{WorldServerImage: "WORLDSERVER_TAG"}
	var out []string
	for _, app := range apps {
		if !app.Realm {
			continue
		}
		realm := strings.TrimPrefix(app.Path, Bases+"/")
		kept, err := KeptTags(filepath.Join(siteDir, "gitops", "apps", app.Name, "kustomization.yaml"))
		if err != nil {
			return nil, err
		}
		file := filepath.Join(realmsDir, realm, "versions.env")
		versions := repo.Env(file)
		names := make([]string, 0, len(kept))
		for name := range kept {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			key := keys[name[strings.LastIndex(name, "/")+1:]]
			deployed := fmt.Sprint(kept[name])
			if key == "" || versions[key] == deployed {
				continue
			}
			out = append(out, fmt.Sprintf("%s: %s=%s, but Kargo deployed %s (Argo CD runs that; set the file to it)",
				relTo(siteDir, file), key, versions[key], deployed))
		}
	}
	return out, nil
}

// Check renders every overlay and compares it with what `make render` gives for the same commit and site.env (server
// versions apart), saying one line each.
func Check(root, siteDir string, say func(string)) error {
	siteDir = ExpandUser(siteDir)
	pinned := filepath.Join(siteDir, Submodule)
	from := root
	if _, err := os.Stat(pinned); err == nil {
		from = pinned
	}
	site, err := SiteValues(siteDir, from)
	if err != nil {
		return err
	}
	found := repo.Glob(filepath.Join(siteDir, "gitops", "apps", "*", "kustomization.yaml"))
	if len(found) == 0 {
		return refuse("no overlays there: run write first")
	}
	// the bases first: an overlay that matches a stale base still deploys the old realm list
	realmsDir, _ := repo.RealmList(siteDir, from)
	stale, err := realms.Differences(BasesOptions(siteDir, from, realmsDir, site))
	if err != nil {
		return err
	}
	for _, line := range stale {
		say(relTo(siteDir, line))
	}
	if len(stale) > 0 {
		return refuse("gitops/%s does not match %s: run write", Bases, relTo(siteDir, realmsDir))
	}
	say(fmt.Sprintf("%s: what %s gives", Bases, relTo(siteDir, realmsDir)))
	// a warning, not a failure: what Argo CD runs is the overlay's
	behind, err := StaleVersions(siteDir, realmsDir, site)
	if err != nil {
		return err
	}
	for _, line := range behind {
		say("warning: " + line)
	}
	wrong := 0
	for _, path := range found {
		count, same, err := checkOne(path, site)
		if err != nil {
			return err
		}
		verdict := "the same as make render"
		if !same {
			wrong++
			verdict = "DIFFERENT from make render"
		}
		say(fmt.Sprintf("%s: %d objects, %s", filepath.Base(filepath.Dir(path)), count, verdict))
	}
	if wrong > 0 {
		return refuse("%d of %d differ", wrong, len(found))
	}
	return nil
}
