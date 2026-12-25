// Package compose writes the kind-compose projects that follow from a site's realm list, one per piece so that each
// comes up, changes and goes down on its own: project-login.yml (the central login: bnetserver and keep-online, for the
// live group and the PTR group), project-<group>.yml for each realm group (its world servers and bot-bridges; live's
// is project-live.yml) and, when there is an LTR group, project-ltr-login.yml (the LTR's own login). A group's file
// runs with shared.yml (its game data and their sync) before it; the Makefile renders each piece's kind-compose file
// from compose/kind-compose.yml.
//
// Every realm is a directory of the realm list, which make kc-render links at build/realms: its settings are that
// realm.env (env_file, rendered into build/env/ by make kc-render), its worldserver.conf that overrides/worldserver.conf,
// its image tags that versions.env (as <KEY>_WORLDSERVER_TAG and <KEY>_BOT_BRIDGE_TAG, build/env/realm-tags.env).
//
// A realm's key is its group less the prefix the realm groups share (the live group's name less its "live", the
// Makefile's KC_PREFIX), a dash, and its ruleset: the PTR's pvp is ptr-pvp, its services world-ptr-pvp and
// bot-bridge-ptr-pvp, its tags PTR_PVP_WORLDSERVER_TAG and PTR_PVP_BOT_BRIDGE_TAG. A group's key is its name less the
// prefix (ptr), its namespace ${<GROUP KEY>_NAMESPACE} (build/env/realm-tags.env: the group's name on this machine).
//
// A group's first realm (in WORLD_PORT order) applies the shared databases' updates (auth, and the group's world and
// hotfixes); the group's other realms start once it is listening, so they never race it for the same database
// (ForeverDeploy #53). The auth database's updates are the login's main group's first realm's: a login, and every other
// group it serves, start only once that world server is listening, through a wait-auth one-shot (it is in another
// project, so depends_on cannot name it). The realms of the PTR and the LTR other than their first are behind a
// profile of their key, which the Makefile turns on (PTR_RULESETS, LTR_RULESETS).
package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realms"
)

// The pieces' files: Project + piece + ".yml". The login's pieces are Login and LTRLogin; a group's is its key.
const (
	Project  = "project-"
	Login    = "login"
	LTRLogin = "ltr-login"
)

// FileName is a piece's file name.
func FileName(piece string) string { return Project + piece + ".yml" }

// Options say what to write from where.
type Options struct {
	// Realms is the realm list: <group>/<ruleset>/realm.env.
	Realms string
	// Out is where the files go: the checkout's compose/, beside the files they extend.
	Out string
	// LiveGroup, PTRGroup and LTRGroup are the site's realm groups (SITE_LIVE_GROUP, SITE_PTR_GROUP, SITE_LTR_GROUP).
	LiveGroup, PTRGroup, LTRGroup string
}

// File is one file to write.
type File struct {
	Path string
	Text string
}

// Prefix is what the realm groups' names share, which keys leave out: the live group's name less its "live"
// ("acme-" for acme-live), or nothing when it does not end in "live" (the Makefile's KC_PREFIX).
func Prefix(liveGroup string) string {
	if p, ok := strings.CutSuffix(liveGroup, "live"); ok {
		return p
	}
	return ""
}

// Key is a realm's key: its group less the prefix, a dash, its ruleset.
func Key(prefix, group, ruleset string) string {
	return strings.TrimPrefix(group, prefix) + "-" + ruleset
}

// EnvKey is a key as an interpolation name's start: ptr-pvp is PTR_PVP.
func EnvKey(key string) string {
	return strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
}

// project is one compose file's realms: its main group first.
type project struct {
	profiled map[string]bool
	prefix   string
	groups   []realms.Group
	// main is the login's main group, for a group that is not it: its first realm waits for main's (wait-auth)
	main *realms.Group
}

func (p project) key(g realms.Group, r realms.Realm) string { return Key(p.prefix, g.Name, r.Ruleset) }

func (p project) rulesets(g realms.Group) string {
	names := make([]string, 0, len(g.Realms))
	for _, r := range g.Realms {
		names = append(names, r.Ruleset)
	}
	return strings.Join(names, ", ")
}

func envFile(g realms.Group, r realms.Realm) string {
	return fmt.Sprintf("../build/env/realms_%s_%s_realm.env", g.Name, r.Ruleset)
}

// GroupKey is a group's key: its name less the prefix.
func GroupKey(prefix, group string) string { return strings.TrimPrefix(group, prefix) }

func (p project) groupKey(g realms.Group) string { return GroupKey(p.prefix, g.Name) }

// waitAuth is the one-shot that waits for the auth database's updates: the main group's first world server listening,
// in its own namespace.
func (p project) waitAuth(main realms.Group) string {
	first := main.Realms[0]
	key := p.key(main, first)
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"  # the auth database's updates are %s's: wait until it is listening, in its own project\n",
		strings.ReplaceAll(key, "-", " "),
	)
	b.WriteString("  wait-auth:\n    extends: { file: templates.yml, service: wait-world }\n")
	fmt.Fprintf(&b, "    environment:\n      WORLD_HOST: world-%s.${%s_NAMESPACE:?make kc-render writes %s_NAMESPACE}\n",
		key, EnvKey(p.groupKey(main)), EnvKey(p.groupKey(main)))
	fmt.Fprintf(&b, "      WORLD_PORT: \"%s\"\n", strings.TrimSpace(first.Settings["WORLD_PORT"]))
	return b.String()
}

// login is the login's and keep-online's services: the login's settings are the main group's first realm's.
func (p project) login(comment string) string {
	g := p.groups[0]
	first := g.Realms[0]
	var b strings.Builder
	b.WriteString("services:\n  login:\n    extends: { file: templates.yml, service: login }\n")
	b.WriteString("    image: ${SITE_REGISTRY}/${LOGIN_IMAGE:-${SERVER_IMAGE}}:${BNETSERVER_TAG}\n")
	b.WriteString(comment)
	fmt.Fprintf(&b, "    env_file: [../build/env/flavors_forever_flavor.env, %s]\n", envFile(g, first))
	b.WriteString("    environment:\n      PUBLIC_ADDRESS: ${SITE_PUBLIC_ADDRESS:?set SITE_PUBLIC_ADDRESS in site.env}\n")
	b.WriteString("    depends_on:\n      wait-auth: { condition: service_completed_successfully }\n\n")
	b.WriteString("  keep-online:\n    extends: { file: templates.yml, service: keep-online }\n")
	fmt.Fprintf(&b, "    env_file: [%s]\n", envFile(g, first))
	b.WriteString("    environment:\n      REALM_IDS: ${KC_REALM_IDS:?make kc-render writes KC_REALM_IDS}\n\n")
	b.WriteString(p.waitAuth(g))
	b.WriteString("\nnetworks:\n  forever: {}\n\nsecrets:\n  forever-certs:\n    external: true\n")
	return b.String()
}

// realm is a realm's world server and bot bridge.
func (p project) realm(gi, ri int) string {
	g, r := p.groups[gi], p.groups[gi].Realms[ri]
	key := p.key(g, r)
	env := EnvKey(key)
	profile := ""
	if ri > 0 && p.profiled[g.Name] {
		profile = fmt.Sprintf("    profiles: [%s]\n", key)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  world-%s:\n%s", key, profile)
	b.WriteString("    extends: { file: templates.yml, service: world }\n")
	fmt.Fprintf(&b, "    image: ${SITE_REGISTRY}/${SERVER_IMAGE}:${%s_WORLDSERVER_TAG}\n", env)
	fmt.Fprintf(&b, "    env_file: [../build/env/flavors_forever_flavor.env, %s]\n", envFile(g, r))
	switch {
	case ri > 0:
		fmt.Fprintf(&b, "    depends_on:\n      world-%s: { condition: service_healthy }\n", p.key(g, g.Realms[0]))
	case p.main != nil:
		b.WriteString("    depends_on:\n      wait-auth: { condition: service_completed_successfully }\n")
	}
	port := strings.TrimSpace(r.Settings["WORLD_PORT"])
	fmt.Fprintf(&b, "    ports: [\"%s:%s\"]\n", port, port)
	fmt.Fprintf(&b, "    configs: [{ source: overrides-%s, target: /opt/trinitycore/overrides/worldserver.conf }]\n", key)
	fmt.Fprintf(&b, "    volumes: [bridge-%s:/opt/trinitycore/bridge]\n", key)
	fmt.Fprintf(&b, "  bot-bridge-%s:\n%s", key, profile)
	b.WriteString("    extends: { file: templates.yml, service: bot-bridge }\n")
	fmt.Fprintf(&b, "    image: ${SITE_REGISTRY}/forever-bot-bridge:${%s_BOT_BRIDGE_TAG}\n", env)
	fmt.Fprintf(&b, "    volumes: [bridge-%s:/bridge]\n", key)
	return b.String()
}

// rule is a section's heading comment: dashes to the 119th column, at least eight.
func rule(text string) string {
	line := "  # --- " + text + " "
	return line + strings.Repeat("-", max(8, 119-len(line))) + "\n"
}

// comment is a paragraph as comment lines of at most 118 columns.
func comment(text string) string {
	var b strings.Builder
	line := "#"
	for _, word := range strings.Fields(text) {
		if len(line)+1+len(word) > 118 && line != "#" {
			b.WriteString(line + "\n")
			line = "#"
		}
		line += " " + word
	}
	return b.String() + line + "\n"
}

// groupText is a group's file: header, its realms (and wait-auth when it is not the login's main group), configs and
// volumes.
func (p project) groupText(header string) string {
	g := p.groups[0]
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("services:\n")
	for ri := range g.Realms {
		if ri > 0 {
			b.WriteString("\n")
		}
		b.WriteString(p.realm(0, ri))
	}
	if p.main != nil {
		b.WriteString("\n" + p.waitAuth(*p.main))
	}
	b.WriteString("\nconfigs:\n")
	for _, r := range g.Realms {
		fmt.Fprintf(
			&b,
			"  overrides-%s: { file: ../build/realms/%s/%s/overrides/worldserver.conf }\n",
			p.key(g, r),
			g.Name,
			r.Ruleset,
		)
	}
	b.WriteString(
		"\nvolumes:\n  # each world server's bot bridge folder, shared with its bot-bridge (and the bots' personas and memories)\n",
	)
	for _, r := range g.Realms {
		fmt.Fprintf(&b, "  bridge-%s:\n", p.key(g, r))
	}
	return b.String()
}

// Header opens every file Write writes.
const Header = "# Written by `forever compose` from your site's realm list (realms/): change the realm there, never this file.\n"

func (p project) groupList() string {
	parts := make([]string, 0, len(p.groups))
	for _, g := range p.groups {
		parts = append(parts, fmt.Sprintf("%s (%s)", g.Name, p.rulesets(g)))
	}
	return strings.Join(parts, " and ")
}

func loginFile(p project, ltr bool) string {
	what := "Piece \"login\": the central login (bnetserver) and keep-online, for the realm groups " + p.groupList() +
		", which are pieces of their own (project-<group>.yml)."
	if ltr {
		what = "Piece \"ltr-login\": the LTR's own login (bnetserver) and keep-online, for its realm group " + p.groupList() +
			" (project-" + p.groupKey(p.groups[0]) + ".yml), on this machine's kind cluster only. The central login and this " +
			"one publish the same ports on 127.0.0.1: run one of them at a time."
	}
	header := Header + "#\n" + comment(what+" It starts once the auth database has its updates (wait-auth).") + "\n"
	return header + p.login("    # the login's settings are the first realm's (k8s/login), with the login's own address\n")
}

func groupFile(p project, ptr bool) string {
	g := p.groups[0]
	names := make([]string, 0, len(g.Realms))
	for _, r := range g.Realms {
		names = append(names, fmt.Sprintf("%q", r.Settings["REALM_NAME"]))
	}
	what := "Piece \"" + p.groupKey(g) + "\": the realm group " + g.Name + " (" + p.rulesets(g) + ": " +
		strings.Join(names, ", ") + "), its world servers and their bot-bridges, in its own namespace; shared.yml (its " +
		"game data) runs before it."
	if ptr {
		var dbs []string
		for _, k := range []string{"WORLD_DB", "HOTFIXES_DB"} {
			if v := g.Realms[0].Settings[k]; v != "" {
				dbs = append(dbs, v)
			}
		}
		what += " Its own world and hotfixes databases"
		if len(dbs) > 0 {
			what += " (" + strings.Join(dbs, ", ") + ")"
		}
		what += "; administrators only."
	}
	return p.groupText(Header + "#\n" + comment(what) + "\n")
}

func find(groups []realms.Group, name string) (realms.Group, bool) {
	for _, g := range groups {
		if g.Name == name && name != "" {
			return g, true
		}
	}
	return realms.Group{}, false
}

// Files are the pieces the realm list has: the login and the live group always (the login needs the live group), the
// PTR group when there is one, and the LTR's login and group when there is an LTR group.
func Files(o Options) ([]File, error) {
	groups, err := realms.Groups(o.Realms)
	if err != nil {
		return nil, err
	}
	prefix := Prefix(o.LiveGroup)
	live, ok := find(groups, o.LiveGroup)
	if !ok {
		return nil, fmt.Errorf("the live realm group %s (SITE_LIVE_GROUP) has no realm in %s", o.LiveGroup, o.Realms)
	}
	file := func(piece, text string) File { return File{filepath.Join(o.Out, FileName(piece)), text} }
	piece := func(g realms.Group) (string, error) {
		k := GroupKey(prefix, g.Name)
		if k == Login || k == LTRLogin || k == "bots" {
			return "", fmt.Errorf("realm group %s: its key %q is a piece's name of its own", g.Name, k)
		}
		return k, nil
	}
	login := project{prefix: prefix, groups: []realms.Group{live}, profiled: map[string]bool{}}
	k, err := piece(live)
	if err != nil {
		return nil, err
	}
	var made []File
	groupFiles := []File{
		file(k, groupFile(project{prefix: prefix, groups: []realms.Group{live}, profiled: map[string]bool{}}, false)),
	}
	ptr := ""
	if g, ok := find(groups, o.PTRGroup); ok && g.Name != live.Name {
		login.groups = append(login.groups, g)
		ptr = g.Name
		if k, err = piece(g); err != nil {
			return nil, err
		}
		groupFiles = append(groupFiles, file(k, groupFile(project{
			prefix: prefix, groups: []realms.Group{g}, profiled: map[string]bool{g.Name: true}, main: &live,
		}, true)))
	}
	made = append(made, file(Login, loginFile(login, false)))
	made = append(made, groupFiles...)
	if g, ok := find(groups, o.LTRGroup); ok && g.Name != live.Name && g.Name != ptr {
		if k, err = piece(g); err != nil {
			return nil, err
		}
		ltr := project{prefix: prefix, groups: []realms.Group{g}, profiled: map[string]bool{g.Name: true}}
		made = append(made, file(LTRLogin, loginFile(ltr, true)), file(k, groupFile(ltr, false)))
	}
	return made, nil
}

// Write writes the pieces the realm list has, and removes a piece's file it no longer has (any project-*.yml it did
// not write now, and the single-project files forever.yml and ltr.yml of before the pieces).
func Write(o Options) ([]File, error) {
	made, err := Files(o)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(o.Out, 0o750); err != nil {
		return nil, err
	}
	written := map[string]bool{}
	for _, f := range made {
		written[f.Path] = true
		if have, readErr := os.ReadFile(filepath.Clean(f.Path)); readErr == nil && string(have) == f.Text {
			continue
		}
		if err := os.WriteFile(f.Path, []byte(f.Text), 0o644); err != nil { //nolint:gosec // compose files are public
			return nil, err
		}
	}
	stale, err := filepath.Glob(filepath.Join(o.Out, Project+"*.yml"))
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"forever.yml", "ltr.yml"} {
		path := filepath.Join(o.Out, name)
		if have, readErr := os.ReadFile(filepath.Clean(path)); readErr == nil && strings.HasPrefix(string(have), Header) {
			stale = append(stale, path)
		}
	}
	for _, path := range stale {
		if !written[path] {
			if err := os.Remove(path); err != nil {
				return nil, err
			}
		}
	}
	return made, nil
}

// Of are the options for a site: its realm list and its group names, written into the checkout's compose/.
func Of(root, realmsDir string, site map[string]string) Options {
	return Options{
		Realms: realmsDir, Out: filepath.Join(root, "compose"),
		LiveGroup: site["SITE_LIVE_GROUP"], PTRGroup: site["SITE_PTR_GROUP"], LTRGroup: site["SITE_LTR_GROUP"],
	}
}
