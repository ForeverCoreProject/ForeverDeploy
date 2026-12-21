// Package realms writes each realm group's and each realm's kustomization (k8s/realms/) from the realm list (realms/).
//
// A realm's kustomization follows from its realm.env alone: its group (the namespace) and ruleset come from its
// directory, its world port from WORLD_PORT, and its name and id (for the comment) from REALM_NAME and REALM_ID. A
// group's game load balancer has one port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not two
// levels down) get nothing. `forever realm add` and `remove` change realms/ and run Write.
package realms

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/blairham/ForeverDeploy/internal/repo"
)

// Header opens every file Write writes.
const Header = "# Written by `forever realms` from realms/: change the realm there and run `make realms`.\n"

// files are a group's own files, in the order they are made.
var groupFiles = []string{"kustomization.yaml", "namespace.yaml", "game-lb.yaml", "rbac.yaml"}

// Realm is one realm of a group: its ruleset (its directory) and its realm.env.
type Realm struct {
	Settings map[string]string
	Ruleset  string
}

// Group is a realm group and its realms, in WORLD_PORT order.
type Group struct {
	Name   string
	Realms []Realm
}

// Groups reads the realm list: every group with a realm, in the order of their paths, stubs left out.
func Groups(realmsDir string) ([]Group, error) {
	var out []Group
	index := map[string]int{}
	for _, path := range repo.Glob(filepath.Join(realmsDir, "*", "*", "realm.env")) {
		settings, err := repo.ReadEnv(path)
		if err != nil {
			return nil, err
		}
		if settings["ENABLED"] == "0" {
			continue
		}
		parts := repo.Parts(path, 3)
		group, ruleset := parts[0], parts[1]
		i, ok := index[group]
		if !ok {
			i = len(out)
			index[group] = i
			out = append(out, Group{Name: group})
		}
		out[i].Realms = append(out[i].Realms, Realm{Ruleset: ruleset, Settings: settings})
	}
	for i := range out {
		ports := map[string]int{}
		for _, r := range out[i].Realms {
			port, err := worldPort(r)
			if err != nil {
				return nil, err
			}
			ports[r.Ruleset] = port
		}
		sort.SliceStable(out[i].Realms, func(a, b int) bool {
			return ports[out[i].Realms[a].Ruleset] < ports[out[i].Realms[b].Ruleset]
		})
	}
	return out, nil
}

func worldPort(r Realm) (int, error) {
	port, ok := r.Settings["WORLD_PORT"]
	if !ok {
		return 0, fmt.Errorf("realm %s has no WORLD_PORT", r.Ruleset)
	}
	n, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil {
		return 0, fmt.Errorf("realm %s: WORLD_PORT=%s is not a number", r.Ruleset, port)
	}
	return n, nil
}

func rel(path, start string) string {
	r, err := filepath.Rel(start, path)
	if err != nil {
		return path
	}
	return r
}

// groupFileTexts are a realm group's own files, written out as they read.
//
//nolint:funlen // four files of template text, which reads best whole
func groupFileTexts(group string, realms []Realm, out, root string) map[string]string {
	here := filepath.Join(out, group)
	flow := make([]string, 0, 2*len(realms))
	ports := make([]string, 0, len(realms))
	worlds := make([]string, 0, len(realms))
	for _, r := range realms {
		flow = append(flow, fmt.Sprintf(`"forever-env-%s"`, r.Ruleset), fmt.Sprintf(`"overrides-%s"`, r.Ruleset))
		ports = append(ports, fmt.Sprintf("    - { name: %s, port: %s, targetPort: world-%s, protocol: TCP }\n",
			r.Ruleset, r.Settings["WORLD_PORT"], r.Ruleset))
		worlds = append(worlds, fmt.Sprintf(`"world-%s"`, r.Ruleset))
	}
	address := "SITE_" + strings.ReplaceAll(strings.ToUpper(group), "-", "_") + "_ADDRESS"
	return map[string]string{
		"kustomization.yaml": Header + `# Realm group ` + group + `: its namespace and what its realms share: the game data volume and its sync Job, the game
# NLB with one world port per realm, and the website's rights here. Each realm is a kustomization below it
# (` + group + `/<ruleset>). Render and apply through the Makefile: make realm-diff REALM=` + group + `, make apply.
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: ` + group + `
# every object and pod, for filtering (kubectl get pods -A -l forever.game/group=` + group + `)
labels:
  - pairs: { app.kubernetes.io/part-of: forever, app.kubernetes.io/component: game-data, forever.game/group: ` + group + ` }
    includeTemplates: true
resources:
  - namespace.yaml
  - ` + rel(
			filepath.Join(root, "k8s", "game-data"),
			here,
		) + `
  - game-lb.yaml
  - rbac.yaml
configMapGenerator:
  - name: versions
    envs: [` + rel(
			filepath.Join(root, "versions.env"),
			here,
		) + `]
    options:
      disableNameSuffixHash: true
      annotations: { config.kubernetes.io/local-config: "true" }
replacements:
  - source: { kind: ConfigMap, name: versions, fieldPath: data.AWS_CLI_TAG }
    targets:
      - select: { kind: Job, name: game-data-sync }
        fieldPaths: ["spec.template.spec.containers.[name=sync].image"]
        options: { delimiter: ":", index: 1 }
`,
		"namespace.yaml": Header + `apiVersion: v1
kind: Namespace
metadata: { name: ` + group + ` }
`,
		"game-lb.yaml": Header + `# The world ports of ` + group + `'s realms, one per realm, on this group's own internet-facing NLB. Each port reaches only
# its own world server: the target port is a name (world-<ruleset>) that only that world server's container carries.
# Its address is ` + address + `, the realms' PUBLIC_ADDRESS.
apiVersion: v1
kind: Service
metadata:
  name: game
  annotations:
    service.beta.kubernetes.io/aws-load-balancer-type: external
    service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
    service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
    service.beta.kubernetes.io/aws-load-balancer-name: ` + group + `
    service.beta.kubernetes.io/aws-load-balancer-target-group-attributes: preserve_client_ip.enabled=true
    service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true
spec:
  type: LoadBalancer
  loadBalancerClass: service.k8s.aws/nlb
  selector: { app: world }
  ports:
` + strings.Join(
			ports,
			"",
		),
		"rbac.yaml": Header + `# The website (the login's namespace, ServiceAccount forever-web) runs the launcher's Server tab against this group's
# world servers: scale and restart them, read their pods, and merge-patch their settings (ForeverLauncher k8s/rbac.yaml).
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: { name: forever-web }
rules:
  - apiGroups: ["apps"]
    resources: ["deployments", "deployments/scale"]
    resourceNames: [` + strings.Join(
			worlds,
			", ",
		) + `]
    verbs: ["get", "list", "patch"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: [` + strings.Join(
			flow,
			", ",
		) + `]
    verbs: ["get", "patch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: { name: forever-web }
subjects: [{ kind: ServiceAccount, name: forever-web, namespace: SITE_LOGIN_NAMESPACE }]
roleRef: { apiGroup: rbac.authorization.k8s.io, kind: Role, name: forever-web }
`,
	}
}

func realmFile(group string, r Realm, realmsDir, out, root string) string {
	here := filepath.Join(out, group, r.Ruleset)
	realm := filepath.Join(realmsDir, group, r.Ruleset)
	flavor, ok := r.Settings["FLAVOR"]
	if !ok {
		flavor = "forever"
	}
	envs := []string{
		rel(filepath.Join(root, "versions.env"), here),
		rel(filepath.Join(root, "flavors", flavor, "versions.env"), here),
		rel(filepath.Join(realm, "versions.env"), here),
	}
	port := r.Settings["WORLD_PORT"]
	ruleset := r.Ruleset
	return Header + `# Realm ` + group + `/` + ruleset + `: "` + r.Settings["REALM_NAME"] + `", realm ` + r.Settings["REALM_ID"] +
		`, world server world-` + ruleset + ` in namespace ` + group + `, world port ` + port + `.
# Settings: flavors/` + flavor + `/flavor.env and ` + group + `/` + ruleset + `/ in the realm list (realm.env, overrides/, versions.env).
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: ` + group + `
nameSuffix: -` + ruleset + `
resources:
  - ` + rel(
		filepath.Join(root, "k8s", "world"),
		here,
	) + `
components:
  - ` + rel(
		filepath.Join(root, "k8s", "world", "versions"),
		here,
	) + `
labels:
  # every object and pod, for filtering (forever.game/realm, below, is also its pods' selector)
  - pairs: { app.kubernetes.io/part-of: forever, app.kubernetes.io/component: world, forever.game/group: ` + group + ` }
    includeTemplates: true
  - pairs: { forever.game/realm: ` + ruleset + ` }
    includeSelectors: true
configMapGenerator:
  - name: versions
    envs: [` + strings.Join(
		envs,
		", ",
	) + `]
    options:
      disableNameSuffixHash: true
      annotations: { config.kubernetes.io/local-config: "true" }
  - name: forever-env
    envs: [` + rel(
		filepath.Join(root, "flavors", flavor, "flavor.env"),
		here,
	) + `, ` + rel(
		filepath.Join(realm, "realm.env"),
		here,
	) + `]
    options: { disableNameSuffixHash: true }
  - name: overrides
    files:
      - worldserver.conf=` + rel(
		filepath.Join(realm, "overrides", "worldserver.conf"),
		here,
	) + `
      - worldserver.conf.example=` + rel(
		filepath.Join(realm, "overrides", "worldserver.conf.example"),
		here,
	) + `
    options: { disableNameSuffixHash: true }
patches:
  # its world port (WORLD_PORT in realm.env), named for the group's game NLB
  - target: { kind: Deployment, name: world }
    patch: |-
      - op: replace
        path: /spec/template/spec/containers/0/ports/0
        value: { containerPort: ` + port + `, name: world-` + ruleset + ` }
`
}

// File is one file Write makes: its absolute path and its text.
type File struct {
	Path string
	Text string
}

// Files is everything under out, in the order it is made.
func Files(realmsDir, out, root string) ([]File, error) {
	realmsDir, out = repo.Resolve(realmsDir), repo.Resolve(out)
	groups, err := Groups(realmsDir)
	if err != nil {
		return nil, err
	}
	var made []File
	for _, g := range groups {
		texts := groupFileTexts(g.Name, g.Realms, out, root)
		for _, name := range groupFiles {
			made = append(made, File{filepath.Join(out, g.Name, name), texts[name]})
		}
		for _, r := range g.Realms {
			made = append(
				made,
				File{filepath.Join(out, g.Name, r.Ruleset, "kustomization.yaml"), realmFile(g.Name, r, realmsDir, out, root)},
			)
		}
	}
	return made, nil
}

func dirs(made []File) map[string]bool {
	out := map[string]bool{}
	for _, f := range made {
		out[filepath.Dir(f.Path)] = true
	}
	return out
}

func subdirs(pattern string) []string {
	var out []string
	for _, p := range repo.Glob(pattern) {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

// Stale are the directories under out that no realm needs any more: whole groups first, then realms of groups that
// stay.
func Stale(out string, made []File) []string {
	out = repo.Resolve(out)
	wanted := dirs(made)
	var groups []string
	for _, d := range subdirs(filepath.Join(out, "*")) {
		if !wanted[d] {
			groups = append(groups, d)
		}
	}
	stale := slices.Clone(groups)
	for _, d := range subdirs(filepath.Join(out, "*", "*")) {
		// a realm of a group that goes is gone with it
		if !wanted[d] && !slices.Contains(groups, filepath.Dir(d)) {
			stale = append(stale, d)
		}
	}
	return stale
}

func same(path, text string) bool {
	have, err := os.ReadFile(filepath.Clean(path))
	return err == nil && string(have) == text
}

// Write makes out what the realm list says: it removes what no realm needs, then writes every file that differs.
func Write(realmsDir, out, root string) ([]File, error) {
	made, err := Files(realmsDir, out, root)
	if err != nil {
		return nil, err
	}
	for _, d := range Stale(out, made) {
		if err := os.RemoveAll(d); err != nil {
			return nil, err
		}
	}
	for _, f := range made {
		if err := os.MkdirAll(filepath.Dir(f.Path), 0o750); err != nil {
			return nil, err
		}
		if !same(f.Path, f.Text) {
			if err := os.WriteFile(f.Path, []byte(f.Text), 0o644); err != nil { //nolint:gosec // kustomizations are public
				return nil, err
			}
		}
	}
	return made, nil
}

// Differences are what Write would change, one line each; none when out is current.
func Differences(realmsDir, out, root string) ([]string, error) {
	made, err := Files(realmsDir, out, root)
	if err != nil {
		return nil, err
	}
	var found []string
	names := map[string]bool{}
	for _, f := range made {
		names[f.Path] = true
		if !same(f.Path, f.Text) {
			found = append(found, f.Path+": would be written")
		}
	}
	for _, d := range Stale(out, made) {
		found = append(found, d+": would be removed")
	}
	wanted := dirs(made)
	var extra []string
	resolved := repo.Resolve(out)
	walkErr := filepath.WalkDir(resolved, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Dir(p) == resolved {
			return nil //nolint:nilerr // what cannot be read is not reported, as before
		}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && !names[p] && wanted[filepath.Dir(p)] {
			extra = append(extra, p)
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	repo.SortPaths(extra)
	for _, p := range extra {
		found = append(found, p+": would be removed")
	}
	return found, nil
}
