// Package realm adds a ruleset to a realm group, or takes one away (README, "Adding and removing a ruleset").
//
// In the site's realm list (then commit, open a pull request on the site repo and deploy as usual): Plan, Add and
// Remove. In a cluster:
// Databases before a realm's first deploy, and Retire after its removal is merged.
package realm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realms"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

// Types are the rulesets a realm may have.
var Types = []string{"pve", "pvp", "rp", "rppvp"}

// cards are the game's ruleset cards (ForeverCore docker/README.md).
var cards = map[string]string{"pve": "Normal", "pvp": "PvP", "rp": "Roleplay", "rppvp": "Roleplay"}

// reservedIDs are deleted by an auth update of the server.
var reservedIDs = []int{71, 72, 73}

const (
	firstID   = 70
	firstPort = 8085
	owned     = "deployment,service,configmap,cronjob,job,persistentvolumeclaim"
)

var (
	groupName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	ruleset   = regexp.MustCompile(`^[a-z][a-z0-9]{0,14}$`)
	// it is written into SQL by the server's entrypoint
	realmName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 -]{0,30}[A-Za-z0-9])?$`)
	database  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,60}$`)
	quantity  = regexp.MustCompile(`^([0-9.]+)([A-Za-z]*)$`)
)

// RefusedError is what the realm command refuses, in one sentence.
type RefusedError struct{ Msg string }

func (r *RefusedError) Error() string { return r.Msg }

func refuse(format string, args ...any) error { return &RefusedError{fmt.Sprintf(format, args...)} }

// Tool is the realm command on one checkout.
type Tool struct {
	// Kubectl runs kubectl on a context; tests replace it.
	Kubectl func(kubeContext, stdin string, args ...string) (string, error)
	// Check renders the group, and the new realm when there is one; tests replace it.
	Check func(group, ruleset string) error
	// Say says a line of progress to the person running it.
	Say   func(string)
	Sleep func(time.Duration)
	Now   func() time.Time
	// Root is the ForeverDeploy checkout.
	Root string
	// Realms is the realm list: the site's realms/, or Root's example when the site has none.
	Realms string
	// FromSite says Realms is the site's own: plan, add and remove change only a site's realm list.
	FromSite bool
	// Login is the namespace with the login's settings and database secrets.
	Login string
	// LiveGroup is the realm group players play on (SITE_LIVE_GROUP): its realms' databases take no group name.
	LiveGroup string
}

// New is the realm command on the checkout at root, for the site at siteDir ("" for none: the checkout's example
// realm list). The login's namespace is SITE_LOGIN_NAMESPACE from the environment (the Makefile and Forever Control
// pass a site's own), else the site's site.env's, else site.defaults.env's; the live group is the site's or the
// default's.
func New(root, siteDir string, say func(string)) (*Tool, error) {
	t := &Tool{Root: root, Say: say, Sleep: time.Sleep, Now: time.Now}
	t.Kubectl = t.kubectl
	t.Check = t.check
	t.Realms, t.FromSite = repo.RealmList(siteDir, root)
	site, err := repo.SiteValues(root, siteDir)
	if err != nil {
		return nil, err
	}
	t.Login = os.Getenv("SITE_LOGIN_NAMESPACE")
	if t.Login == "" {
		t.Login = site["SITE_LOGIN_NAMESPACE"]
	}
	if t.Login == "" {
		return nil, errors.New("site.defaults.env has no SITE_LOGIN_NAMESPACE")
	}
	t.LiveGroup = site["SITE_LIVE_GROUP"]
	return t, nil
}

// bases are where add and remove write the kustomizations that follow from the realm list, to check that they
// render: the checkout's build/bases/, as the Makefile's.
func (t *Tool) bases() realms.Options {
	return realms.Options{
		Realms: t.Realms, Out: filepath.Join(t.Root, "build", "bases"), Root: t.Root, LiveGroup: t.LiveGroup,
	}
}

// editable refuses to change the checkout's example realm list: a site's realms are its own.
func (t *Tool) editable() error {
	if t.FromSite {
		return nil
	}
	return refuse("Your site has no realm list (realms/) to change: copy ForeverDeploy's example realms/ into your " +
		"site, or give the site with -site.")
}

func (t *Tool) run(stdin string, args ...string) (string, error) {
	return t.runIn(t.Root, stdin, args...)
}

func (t *Tool) runIn(dir, stdin string, args ...string) (string, error) {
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
		said := strings.TrimSpace(errOut.String())
		if said == "" {
			said = strings.TrimSpace(out.String())
		}
		return "", refuse("%s: %s", args[0], said)
	}
	return out.String(), nil
}

func (t *Tool) say(text string) { t.Say(text) }

// Split is GROUP/RULESET's two parts.
func Split(realm string) (group, rules string, err error) {
	group, rules, _ = strings.Cut(realm, "/")
	if !groupName.MatchString(group) || !ruleset.MatchString(rules) {
		return "", "", refuse("A realm is GROUP/RULESET; the ruleset is up to 15 small letters and digits.")
	}
	return group, rules, nil
}

type key struct{ group, ruleset string }

// realms are every realm.env of the realm list, in the order of their paths.
func (t *Tool) realms() ([]key, map[key]map[string]string) {
	envs := repo.Glob(filepath.Join(t.Realms, "*", "*", "realm.env"))
	order := make([]key, 0, len(envs))
	found := map[key]map[string]string{}
	for _, p := range envs {
		parts := repo.Parts(p, 3)
		k := key{parts[0], parts[1]}
		order = append(order, k)
		found[k] = repo.Env(p)
	}
	return order, found
}

var envKey = map[string]*regexp.Regexp{}

func everUsedLine(name string) *regexp.Regexp {
	if r, ok := envKey[name]; ok {
		return r
	}
	r := regexp.MustCompile(`(?m)^[+-]` + regexp.QuoteMeta(name) + `=(.*)$`)
	envKey[name] = r
	return r
}

// everUsed is every value name has had in a realm's settings, in this branch's history too: a removed realm's
// characters are still in its databases, so neither its id nor its database names may come back.
func (t *Tool) everUsed(name string) (map[string]bool, error) {
	found := map[string]bool{}
	_, known := t.realms()
	for _, e := range known {
		if v, ok := e[name]; ok {
			found[v] = true
		}
	}
	for _, p := range repo.Glob(filepath.Join(t.Root, "local", "*.env")) {
		if v, ok := repo.Env(p)[name]; ok {
			found[v] = true
		}
	}
	// this checkout's history: the realm list lived here before sites had their own
	log, err := t.run("", "git", "log", "-p", "--no-color", "--format=", "--", "realms", "local")
	if err != nil {
		return nil, err
	}
	// and the site's, when its realm list is in a git repository of its own
	if t.FromSite {
		if _, notRepo := t.runIn(t.Realms, "", "git", "rev-parse", "--git-dir"); notRepo == nil {
			mine, err := t.runIn(t.Realms, "", "git", "log", "-p", "--no-color", "--format=", "--", ".")
			if err != nil {
				return nil, err
			}
			log += mine
		}
	}
	for _, m := range everUsedLine(name).FindAllStringSubmatch(log, -1) {
		found[strings.TrimSpace(m[1])] = true
	}
	return found, nil
}

// Wish is what plan and add are asked for.
type Wish struct {
	Realm   string
	Type    string
	Name    string
	Source  string
	Context string
	Open    bool
}

// Plan is what adding a realm would choose, in the order it is said.
type Plan = *value.Map

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func atoi(s string) (int, error) { return strconv.Atoi(strings.TrimSpace(s)) }

// digitsValue is the number s spells, once isDigits has said it is one (0 for one too long for an int).
func digitsValue(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// collation is what TrinityCore's own databases are made with.
const collation = "utf8mb4_unicode_ci"

// Plan says what adding w would choose: its id, port and databases, and whether the cluster has room.
//
//nolint:gocognit,gocyclo,funlen // the checks run in the order they are said
func (t *Tool) Plan(w Wish) (Plan, error) {
	if err := t.editable(); err != nil {
		return nil, err
	}
	group, rules, err := Split(w.Realm)
	if err != nil {
		return nil, err
	}
	order, known := t.realms()
	var siblings []string
	for _, k := range order {
		if k.group == group {
			siblings = append(siblings, k.ruleset)
		}
	}
	if len(siblings) == 0 {
		return nil, refuse(
			"There is no realm group %s. A new group also needs Terraform and an address; see the README.",
			group,
		)
	}
	if slices.Contains(siblings, rules) {
		return nil, refuse("%s exists already.", w.Realm)
	}
	if !realmName.MatchString(w.Name) || strings.ContainsAny(w.Name, "\n") {
		return nil, refuse("A name is up to 32 letters, digits, spaces and hyphens.")
	}
	for _, k := range order {
		if strings.EqualFold(known[k]["REALM_NAME"], w.Name) {
			return nil, refuse("Another realm is named %s.", w.Name)
		}
	}
	// the game has one card per ruleset in a group: a second realm behind the same card could not be chosen
	for _, s := range siblings {
		if c, ok := cards[known[key{group, s}]["REALM_TYPE"]]; ok && c == cards[w.Type] {
			return nil, refuse(
				"%s already has a %s realm (%s), and the game shows one of each per group.",
				group,
				cards[w.Type],
				s,
			)
		}
	}
	source := w.Source
	if source == "" {
		source = siblings[0]
	}
	if !slices.Contains(siblings, source) {
		return nil, refuse("There is no %s/%s to copy.", group, source)
	}
	usedIDs, err := t.everUsed("REALM_ID")
	if err != nil {
		return nil, err
	}
	realmID := firstID
	for i := range usedIDs {
		if isDigits(i) {
			n := digitsValue(i)
			realmID = max(realmID, n)
		}
	}
	for _, i := range reservedIDs {
		realmID = max(realmID, i)
	}
	realmID++
	ports := map[int]bool{}
	for _, k := range order {
		if p := known[k]["WORLD_PORT"]; isDigits(p) {
			n := digitsValue(p)
			ports[n] = true
		}
	}
	port := math.MinInt
	for _, s := range siblings {
		p, ok := known[key{group, s}]["WORLD_PORT"]
		n := firstPort
		if ok {
			if n, err = atoi(p); err != nil {
				return nil, fmt.Errorf("%s/%s: WORLD_PORT=%s is not a number", group, s, p)
			}
		}
		port = max(port, n)
	}
	port++
	for ports[port] {
		port++
	}
	// the live group's realms' databases are characters_<ruleset>; another group's add its name, less what it shares
	// with the live group's (live group acme-live, group acme-ptr: characters_ptr_<ruleset>)
	part := group
	if prefix, ok := strings.CutSuffix(t.LiveGroup, "live"); ok && prefix != "" {
		part = strings.ReplaceAll(part, prefix, "")
	}
	part = strings.ReplaceAll(part, "-", "_")
	suffix := part + "_" + rules
	if group == t.LiveGroup {
		suffix = rules
	}
	characters, err := t.everUsed("CHARACTERS_DB")
	if err != nil {
		return nil, err
	}
	playerbots := map[string]bool{}
	if !characters["characters_"+suffix] {
		if playerbots, err = t.everUsed("PLAYERBOT_DB"); err != nil {
			return nil, err
		}
	}
	if characters["characters_"+suffix] || playerbots["playerbot_"+suffix] {
		suffix += "_" + strconv.Itoa(realmID)
	}
	room := ""
	if w.Context != "" {
		if room, err = t.room(w.Context, group); err != nil {
			return nil, err
		}
	}
	return value.NewMap(
		"realm", w.Realm, "group", group, "ruleset", rules, "source", source, "name", w.Name, "type", w.Type,
		"id", int64(realmID), "port", int64(port), "characters", "characters_"+suffix, "playerbot", "playerbot_"+suffix,
		"version", repo.Env(filepath.Join(t.Realms, group, source, "versions.env"))["WORLDSERVER_TAG"],
		"open", w.Open, "room", room,
	), nil
}

// SetKey is text with KEY=value: in its place, else at the end under comment.
func SetKey(text, name, val, comment string) string {
	line := name + "=" + val
	there := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `=.*$`)
	if there.MatchString(text) {
		return there.ReplaceAllLiteralString(text, line)
	}
	out := strings.TrimRight(text, "\n") + "\n"
	if comment != "" {
		out += "# " + comment + "\n"
	}
	return out + line + "\n"
}

// copyTree is shutil.copytree: from's files and directories at to, which must not exist, with their modes and times.
// Both are a realm's directory, which Split has checked the names of.
func copyTree(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.PathError{Op: "copytree", Path: to, Err: os.ErrExist}
	}
	//nolint:gosec // G122: the site's own realm list, not a directory anyone else writes to
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(dest, info.Mode().Perm())
		}
		text, err := os.ReadFile(filepath.Clean(p))
		if err != nil {
			return err
		}
		if err := os.WriteFile(dest, text, info.Mode().Perm()); err != nil { //nolint:gosec // G703: see above
			return err
		}
		return os.Chtimes(dest, info.ModTime(), info.ModTime())
	})
}

// renameIn runs renamed over the text of every regular file under dir.
func renameIn(dir string, renamed func(string) string) error {
	//nolint:gosec // G122: the realm directory copyTree just made
	return filepath.WalkDir(dir, func(f string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := os.Stat(f)
		if err != nil || !info.Mode().IsRegular() {
			return nil //nolint:nilerr // only regular files are renamed
		}
		text, err := os.ReadFile(filepath.Clean(f))
		if err != nil {
			return err
		}
		return os.WriteFile(f, []byte(renamed(string(text))), info.Mode().Perm())
	})
}

// writeSettings sets the new realm's keys in its realm.env.
func writeSettings(settings string, p Plan, w Wish) error {
	b, err := os.ReadFile(filepath.Clean(settings))
	if err != nil {
		return err
	}
	text := string(b)
	for _, kv := range [][2]string{
		{"REALM_ID", value.Str(mustGet(p, "id"))}, {"REALM_TYPE", w.Type}, {"REALM_NAME", w.Name}, {"WORLD_PORT", value.Str(mustGet(p, "port"))},
	} {
		text = SetKey(text, kv[0], kv[1], "")
	}
	text = SetKey(
		text,
		"CHARACTERS_DB",
		p.String("characters"),
		"its own databases (`forever realm databases` creates them)",
	)
	text = SetKey(text, "PLAYERBOT_DB", p.String("playerbot"), "")
	text = SetKey(text, "AUTH_UPDATES", "0", "the auth database's updates are the first realm's to apply")
	security := "3"
	if w.Open {
		security = "0"
	}
	text = SetKey(
		text,
		"REALM_SECURITY",
		security,
		"who sees it: 0 everyone, 3 administrators (auth.realmlist.allowedSecurityLevel)",
	)
	info, err := os.Stat(settings)
	if err != nil {
		return err
	}
	return os.WriteFile(settings, []byte(text), info.Mode().Perm()) //nolint:gosec // G703: a realm's own realm.env
}

// Add writes the files of the realm w asks for: its directory, copied from its source and renamed, its settings, and
// its kustomization and port (realms.Write). It returns its plan.
func (t *Tool) Add(w Wish) (Plan, error) {
	p, err := t.Plan(w)
	if err != nil {
		return nil, err
	}
	group, old, rules := p.String("group"), p.String("source"), p.String("ruleset")
	worldOld := regexp.MustCompile(`\bworld-` + regexp.QuoteMeta(old) + `\b`)
	renamed := func(text string) string {
		text = strings.ReplaceAll(text, group+"/"+old, group+"/"+rules)
		return worldOld.ReplaceAllLiteralString(text, "world-"+rules)
	}
	source, target := filepath.Join(t.Realms, group, old), filepath.Join(t.Realms, group, rules)
	if err := copyTree(source, target); err != nil {
		return nil, err
	}
	if err := renameIn(target, renamed); err != nil {
		return nil, err
	}
	if err := writeSettings(filepath.Join(target, "realm.env"), p, w); err != nil {
		return nil, err
	}
	// its kustomization, and its port on the group's NLB, to see that they render
	if _, err := realms.Write(t.bases()); err != nil {
		return nil, err
	}
	if err := t.Check(group, rules); err != nil {
		return nil, err
	}
	return p, nil
}

func mustGet(m *value.Map, k string) any {
	v, _ := m.Get(k)
	return v
}

// check says whether both still render, and whether the new realm's objects carry its name.
func (t *Tool) check(group, rules string) error {
	render := []string{"kubectl", "kustomize", "--load-restrictor", "LoadRestrictionsNone"}
	out := t.bases().Out
	if _, err := t.run("", append(render, filepath.Join(out, group))...); err != nil {
		return err
	}
	if rules != "" {
		text, err := t.run("", append(render, filepath.Join(out, group, rules))...)
		if err != nil {
			return err
		}
		if !strings.Contains(text, "name: world-"+rules+"\n") {
			return refuse("The new realm does not render as expected.")
		}
	}
	return nil
}

// Remove takes a realm's files out, and its kustomization and port (realms.Write).
func (t *Tool) Remove(realm string) (*value.Map, error) {
	if err := t.editable(); err != nil {
		return nil, err
	}
	group, rules, err := Split(realm)
	if err != nil {
		return nil, err
	}
	order, known := t.realms()
	this, ok := known[key{group, rules}]
	if !ok {
		return nil, refuse("There is no %s.", realm)
	}
	if this["AUTH_UPDATES"] != "0" {
		return nil, refuse(
			"%s is the first realm: it keeps the accounts database up to date, so it cannot be removed.",
			realm,
		)
	}
	count, first := 0, math.MaxInt
	for _, k := range order {
		if k.group != group {
			continue
		}
		count++
		id, err := atoi(known[k]["REALM_ID"])
		if err != nil {
			return nil, fmt.Errorf("%s/%s: REALM_ID=%s is not a number", k.group, k.ruleset, known[k]["REALM_ID"])
		}
		first = min(first, id)
	}
	if count == 1 {
		return nil, refuse("%s is the last realm of %s. Removing a whole group is done by hand.", realm, group)
	}
	if id, idErr := atoi(this["REALM_ID"]); idErr == nil && id == first {
		return nil, refuse("%s is the first realm of %s: the group is named after it, so it cannot be removed.", realm, group)
	}
	if err := os.RemoveAll(filepath.Join(t.Realms, group, rules)); err != nil {
		return nil, err
	}
	// drops its kustomization and its port, to see that the group still renders
	if _, err := realms.Write(t.bases()); err != nil {
		return nil, err
	}
	if err := t.Check(group, ""); err != nil {
		return nil, err
	}
	return value.NewMap("realm", realm, "name", this["REALM_NAME"]), nil
}

// ---- in a cluster

func (t *Tool) kubectl(kubeContext, stdin string, args ...string) (string, error) {
	return t.run(stdin, append([]string{"kubectl", "--context", kubeContext, "--request-timeout=60s"}, args...)...)
}

// Mebibytes is a Kubernetes memory quantity in MiB.
func Mebibytes(q any) (float64, error) {
	text := value.Str(q)
	m := quantity.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("not a quantity: %s", text)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, fmt.Errorf("not a quantity: %s", text)
	}
	unit := map[string]float64{
		"": math.Pow(2, -20), "k": 1e3 / math.Pow(2, 20), "M": 1e6 / math.Pow(2, 20), "G": 1e9 / math.Pow(2, 20),
		"Ki": math.Pow(2, -10), "Mi": 1, "Gi": math.Pow(2, 10),
	}
	u, ok := unit[m[2]]
	if !ok {
		return 0, fmt.Errorf("not a quantity this knows: %s", text)
	}
	return n * u, nil
}

func memoryOf(c any) (float64, error) {
	m := value.AsMap(c)
	q, ok := m.Map("resources").Map("requests").Get("memory")
	if !ok {
		q = int64(0)
	}
	return Mebibytes(q)
}

func requested(pod *value.Map) (float64, error) {
	spec := pod.Map("spec")
	sum := 0.0
	for _, c := range spec.List("containers") {
		n, err := memoryOf(c)
		if err != nil {
			return 0, err
		}
		sum += n
	}
	most := sum
	for _, c := range spec.List("initContainers") {
		n, err := memoryOf(c)
		if err != nil {
			return 0, err
		}
		most = max(most, n)
	}
	return most, nil
}

// freeOn is the memory the node name has left (MiB) once the pods running there have theirs.
func freeOn(nodes, pods []*value.Map, name string) (float64, error) {
	var node *value.Map
	for _, n := range nodes {
		if n.Map("metadata").String("name") == name {
			node = n
			break
		}
	}
	if node == nil {
		return 0, fmt.Errorf("no node %s", name)
	}
	free, err := Mebibytes(mustGet(node.Map("status").Map("allocatable"), "memory"))
	if err != nil {
		return 0, err
	}
	for _, p := range pods {
		phase := p.Map("status").String("phase")
		if p.Map("spec").String("nodeName") != name || phase == "Succeeded" || phase == "Failed" {
			continue
		}
		n, err := requested(p)
		if err != nil {
			return 0, err
		}
		free -= n
	}
	return free, nil
}

// Fits says what to say when the group's node has no room for one more world server, else "". They all run on one
// node: the one with the group's game data volume.
func Fits(nodes, pods []*value.Map, group string) (string, error) {
	var worlds, placed, waiting []*value.Map
	for _, p := range pods {
		meta := p.Map("metadata")
		if meta.String("namespace") == group && meta.Map("labels").String("forever.game/data") == "true" {
			worlds = append(worlds, p)
			if value.Truthy(mustGet(p.Map("spec"), "nodeName")) {
				placed = append(placed, p)
			} else {
				waiting = append(waiting, p)
			}
		}
	}
	if len(placed) == 0 {
		return fmt.Sprintf("No world server of %s runs, so nothing says whether one more fits.", group), nil
	}
	name := placed[0].Map("spec").String("nodeName")
	free, err := freeOn(nodes, pods, name)
	if err != nil {
		return "", err
	}
	for _, p := range waiting {
		n, err := requested(p)
		if err != nil {
			return "", err
		}
		free -= n
	}
	needed := math.Inf(-1)
	for _, p := range worlds {
		n, err := requested(p)
		if err != nil {
			return "", err
		}
		needed = max(needed, n)
	}
	if free >= needed {
		return "", nil
	}
	return fmt.Sprintf("It will not fit: a group's world servers share one node, which has %.1f GB left of the "+
		"%.1f GB one needs. It would wait until that node is bigger.", max(free, 0)/1024, needed/1024), nil
}

func (t *Tool) items(kubeContext string, args ...string) ([]*value.Map, error) {
	text, err := t.Kubectl(kubeContext, "", args...)
	if err != nil {
		return nil, err
	}
	doc, err := value.Document([]byte(text))
	if err != nil {
		return nil, err
	}
	m := value.AsMap(doc)
	var out []*value.Map
	for _, i := range m.List("items") {
		if item, ok := i.(*value.Map); ok {
			out = append(out, item)
		}
	}
	return out, nil
}

func (t *Tool) room(kubeContext, group string) (string, error) {
	items, err := t.items(kubeContext, "get", "nodes,pods", "-A", "-o", "json")
	if err != nil {
		return "", err
	}
	var nodes, pods []*value.Map
	for _, i := range items {
		switch i.String("kind") {
		case "Node":
			nodes = append(nodes, i)
		case "Pod":
			pods = append(pods, i)
		}
	}
	return Fits(nodes, pods, group)
}

// SQLJob is a Job that runs sql on the login's database server, with the login's own settings and secrets.
func (t *Tool) SQLJob(name, sql string, admin bool) *value.Map {
	secret, field, user := "forever-secrets", "DB_PASSWORD", "$DB_USER"
	if admin {
		secret, field, user = "rds-admin", "password", "admin"
	}
	script := `MYSQL_PWD="$PASSWORD" mysql -h"$DB_HOST" -P"${DB_PORT:-3306}" -u"` + user + `" -e "$SQL"`
	return value.NewMap(
		"apiVersion", "batch/v1", "kind", "Job",
		"metadata", value.NewMap("name", name, "namespace", t.Login,
			"labels", value.NewMap("app.kubernetes.io/part-of", "forever", "app.kubernetes.io/component", "login")),
		"spec", value.NewMap("backoffLimit", int64(1), "ttlSecondsAfterFinished", int64(600), "template", value.NewMap(
			"spec", value.NewMap("restartPolicy", "Never", "containers", []any{value.NewMap(
				"name", "sql", "image", "mysql:"+repo.Env(filepath.Join(t.Root, "versions.env"))["MYSQL_TAG"],
				"command", []any{"sh", "-c", script},
				"envFrom", []any{value.NewMap("configMapRef", value.NewMap("name", "forever-env"))},
				"env", []any{
					value.NewMap("name", "SQL", "value", sql),
					value.NewMap(
						"name",
						"PASSWORD",
						"valueFrom",
						value.NewMap("secretKeyRef", value.NewMap("name", secret, "key", field)),
					),
				},
			)}),
		)),
	)
}

// Cluster is where databases and retire act.
type Cluster struct {
	Context string
	DryRun  bool
}

func (t *Tool) runSQL(c Cluster, what, sql string, admin bool) error {
	name := fmt.Sprintf("realm-%s-%d", what, t.Now().Unix())
	args := []string{"create"}
	if c.DryRun {
		args = append(args, "--dry-run=server")
	}
	if _, err := t.Kubectl(c.Context, value.JSON(t.SQLJob(name, sql, admin)), append(args, "-f", "-")...); err != nil {
		return err
	}
	if c.DryRun {
		return nil
	}
	for range 90 {
		text, err := t.Kubectl(c.Context, "", "-n", t.Login, "get", "job", name, "-o", "json")
		if err != nil {
			return err
		}
		doc, err := value.Document([]byte(text))
		if err != nil {
			return err
		}
		job := value.AsMap(doc)
		status := job.Map("status")
		if value.Truthy(mustGet(status, "succeeded")) {
			return nil
		}
		for _, cond := range status.List("conditions") {
			if m, ok := cond.(*value.Map); ok && m.String("type") == "Failed" && m.String("status") == "True" {
				logs, err := t.Kubectl(c.Context, "", "-n", t.Login, "logs", "job/"+name)
				if err != nil {
					return err
				}
				return refuse("The database refused: %s", strings.TrimSpace(logs))
			}
		}
		t.Sleep(2 * time.Second)
	}
	return refuse("The job %s in %s has not finished after 3 minutes.", name, t.Login)
}

// Databases creates a realm's databases, before its first deploy.
func (t *Tool) Databases(realm string, c Cluster) error {
	group, rules, err := Split(realm)
	if err != nil {
		return err
	}
	_, known := t.realms()
	settings, ok := known[key{group, rules}]
	if !ok || len(settings) == 0 {
		return refuse("There is no %s in the realm list.", realm)
	}
	// a flavor's own databases (AUTH_DB, WORLD_DB, HOTFIXES_DB in its flavor.env) under the realm's: the realm's
	// settings are its flavor's and then its own, as in its forever-env ConfigMap
	flavor := settings["FLAVOR"]
	if flavor == "" {
		flavor = realms.Central
	}
	merged := repo.Env(filepath.Join(t.Root, "flavors", flavor, "flavor.env"))
	for k, v := range settings {
		merged[k] = v
	}
	settings = merged
	var sql []string
	for _, d := range [][2]string{
		{"AUTH_DB", collation},
		{"CHARACTERS_DB", collation},
		{"PLAYERBOT_DB", "utf8mb4_0900_ai_ci"},
		{"WORLD_DB", collation},
		{"HOTFIXES_DB", collation},
	} {
		name := settings[d[0]]
		if name == "" {
			continue
		}
		if !database.MatchString(name) || strings.Contains(name, "\n") {
			return refuse("%s=%s is not a database name.", d[0], name)
		}
		user, ok := settings["DB_USER"]
		if !ok {
			return fmt.Errorf("%s has no DB_USER", realm)
		}
		sql = append(
			sql,
			fmt.Sprintf("CREATE DATABASE IF NOT EXISTS %s DEFAULT CHARACTER SET utf8mb4 COLLATE %s;", name, d[1]),
			fmt.Sprintf("GRANT ALL PRIVILEGES ON %s.* TO '%s'@'%%';", name, user),
		)
		t.say("database " + name)
	}
	if err := t.runSQL(c, "databases", strings.Join(sql, " "), true); err != nil {
		return err
	}
	if c.DryRun {
		t.say("Nothing was changed (dry run).")
	} else {
		t.say("The databases are there.")
	}
	return nil
}

// Retire deletes what still runs of a realm whose removal is merged (with DryRun: only says what). Its databases stay.
//
//nolint:gocognit,gocyclo,funlen // the steps of a retirement, in order
func (t *Tool) Retire(realm string, c Cluster) error {
	group, rules, err := Split(realm)
	if err != nil {
		return err
	}
	order, known := t.realms()
	if _, ok := known[key{group, rules}]; ok {
		return refuse("%s is still in the realm list. Merge its removal first.", realm)
	}
	if !slices.ContainsFunc(order, func(k key) bool { return k.group == group }) {
		return refuse("The realm list has no realm group %s.", group)
	}
	labels := "forever.game/group=" + group + ",forever.game/realm=" + rules
	text, err := t.Kubectl(c.Context, "", "-n", group, "get", "configmap", "forever-env-"+rules, "-o", "json")
	if err != nil {
		return err
	}
	doc, err := value.Document([]byte(text))
	if err != nil {
		return err
	}
	cm := value.AsMap(doc)
	if !cm.Has("data") {
		return fmt.Errorf("the ConfigMap forever-env-%s has no data", rules)
	}
	config := cm.Map("data")
	realmID := config.String("REALM_ID")
	staying := false
	for _, k := range order {
		if v, ok := known[k]["REALM_ID"]; ok && v == realmID {
			staying = true
		}
	}
	if !config.Has("AUTH_UPDATES") || config.String("AUTH_UPDATES") != "0" || !isDigits(realmID) || staying {
		return refuse("The cluster's %s has the settings of a realm that stays (realm %s).", realm, realmID)
	}
	var flags []string
	if c.DryRun {
		flags = []string{"--dry-run=server"}
	}
	t.say("Stopping " + value.Str(mustGet(config, "REALM_NAME")) + "…")
	scale := append(append([]string{"-n", group, "scale"}, flags...), "deployment", "-l", labels, "--replicas=0")
	if _, err := t.Kubectl(c.Context, "", scale...); err != nil {
		return err
	}
	if !c.DryRun {
		stopped := false
		for range 100 {
			left, getErr := t.Kubectl(c.Context, "", "-n", group, "get", "pods", "-l", labels+",app=world", "-o", "name")
			if getErr != nil {
				return getErr
			}
			if strings.TrimSpace(left) == "" {
				stopped = true
				break
			}
			t.Sleep(2 * time.Second)
		}
		if !stopped {
			return refuse("The world server has not stopped after 3 minutes. Nothing was deleted; try again.")
		}
	}
	// the settings that name the realm go last, so that a failure before that can be run again
	t.say("Taking realm " + realmID + " off the realm list…")
	if err := t.runSQL(c, "retire", "DELETE FROM auth.realmlist WHERE id="+realmID+";", false); err != nil {
		return err
	}
	var kept []string
	for _, k := range []string{"CHARACTERS_DB", "PLAYERBOT_DB"} {
		if v := config.String(k); v != "" {
			kept = append(kept, v)
		}
	}
	del := append(append([]string{"-n", group, "delete"}, flags...), owned, "-l", labels, "--wait=false")
	deleted, delErr := t.Kubectl(c.Context, "", del...)
	if delErr != nil {
		return delErr
	}
	t.say(strings.TrimSpace(deleted))
	t.say("Its characters stay, in the databases " + strings.Join(kept, " and ") + ".")
	return nil
}
