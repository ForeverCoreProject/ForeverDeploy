// Package compose writes the kind-compose projects that follow from a site's realm list: forever.yml (the login, the
// live group and the PTR group) and ltr.yml (the LTR group, with a login of its own). kind-compose.yml and
// kind-compose.ltr.yml run them with shared.yml before them.
//
// Every realm is a directory of the realm list, which make kc-render links at build/realms: its settings are that
// realm.env (env_file, rendered into build/env/ by make kc-render), its worldserver.conf that overrides/worldserver.conf,
// its image tags that versions.env (as <KEY>_WORLDSERVER_TAG and <KEY>_BOT_BRIDGE_TAG, build/env/realm-tags.env).
//
// A realm's key is its group less the prefix the realm groups share (the live group's name less its "live", the
// Makefile's KC_PREFIX), a dash, and its ruleset: the PTR's pvp is ptr-pvp, its services world-ptr-pvp and
// bot-bridge-ptr-pvp, its tags PTR_PVP_WORLDSERVER_TAG and PTR_PVP_BOT_BRIDGE_TAG.
//
// A group's first realm (in WORLD_PORT order) applies the shared databases' updates (auth, and the group's world and
// hotfixes); the group's other realms start once it is listening, so they never race it for the same database
// (ForeverDeploy #53). The project's other groups' first realms wait for its main group's first realm, whose updates
// the auth database takes. The realms of the PTR and the LTR other than their first are behind a profile of their key,
// which the Makefile turns on (PTR_RULESETS, LTR_RULESETS).
package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realms"
)

// The two projects' files.
const (
	Forever = "forever.yml"
	LTR     = "ltr.yml"
)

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

// login is the login's and keep-online's services: the login's settings are the main group's first realm's.
func (p project) login(comment string) string {
	g := p.groups[0]
	first := g.Realms[0]
	var b strings.Builder
	b.WriteString("services:\n  login:\n    extends: { file: templates.yml, service: login }\n")
	b.WriteString("    image: ${SITE_REGISTRY}/${SERVER_IMAGE}:${BNETSERVER_TAG}\n")
	b.WriteString(comment)
	fmt.Fprintf(&b, "    env_file: [../build/env/flavors_forever_flavor.env, %s]\n", envFile(g, first))
	b.WriteString("    environment:\n      PUBLIC_ADDRESS: ${SITE_PUBLIC_ADDRESS:?set SITE_PUBLIC_ADDRESS in site.env}\n")
	fmt.Fprintf(&b, "    depends_on:\n      world-%s: { condition: service_healthy }\n\n", p.key(g, first))
	b.WriteString("  keep-online:\n    extends: { file: templates.yml, service: keep-online }\n")
	fmt.Fprintf(&b, "    env_file: [%s]\n", envFile(g, first))
	b.WriteString("    environment:\n      REALM_IDS: ${KC_REALM_IDS:?make kc-render writes KC_REALM_IDS}\n")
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
	case gi > 0:
		main := p.key(p.groups[0], p.groups[0].Realms[0])
		fmt.Fprintf(
			&b,
			"    depends_on:\n      world-%s: { condition: service_healthy }   # the auth database's updates are %s's\n",
			main,
			strings.ReplaceAll(main, "-", " "),
		)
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

// text is the whole file: header, services (with a heading per group when headings has one), configs and volumes.
func (p project) text(header, loginComment string, headings map[string]string, volumesComment string) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString(p.login(loginComment))
	for gi, g := range p.groups {
		b.WriteString("\n")
		if h, ok := headings[g.Name]; ok {
			b.WriteString(h)
		}
		for ri := range g.Realms {
			if ri > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p.realm(gi, ri))
		}
	}
	b.WriteString("\nconfigs:\n")
	for _, g := range p.groups {
		for _, r := range g.Realms {
			fmt.Fprintf(
				&b,
				"  overrides-%s: { file: ../build/realms/%s/%s/overrides/worldserver.conf }\n",
				p.key(g, r),
				g.Name,
				r.Ruleset,
			)
		}
	}
	b.WriteString("\nvolumes:\n" + volumesComment)
	for _, g := range p.groups {
		for _, r := range g.Realms {
			fmt.Fprintf(&b, "  bridge-%s:\n", p.key(g, r))
		}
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

func foreverFile(p project, ptr string) string {
	header := Header + "#\n" + comment(
		"Project \"forever\": everything a remote deployment runs, as compose services on one "+
			"cluster: the central login and the realm groups "+p.groupList()+". kind-compose.yml runs it with shared.yml "+
			"before it, on EKS (target eks) or on this machine's kind cluster when there is no remote deployment (target "+
			"local). The LTR has a project of its own (ltr.yml). internal/compose says how each realm becomes its services.",
	) + "\n"
	headings := map[string]string{p.groups[0].Name: rule(p.groups[0].Name)}
	if ptr != "" {
		var dbs []string
		settings := p.groups[len(p.groups)-1].Realms[0].Settings
		for _, k := range []string{"WORLD_DB", "HOTFIXES_DB"} {
			if v := settings[k]; v != "" {
				dbs = append(dbs, v)
			}
		}
		text := ptr + ": its own world and hotfixes databases"
		if len(dbs) > 0 {
			text += " (" + strings.Join(dbs, ", ") + ")"
		}
		headings[ptr] = "  # --- " + text + ", administrators only --------\n"
	}
	return p.text(
		header,
		"    # the login's settings are the first realm's (k8s/login), with the login's own address\n",
		headings,
		"  # each world server's bot bridge folder, shared with its bot-bridge (and the bots' personas and memories)\n",
	)
}

func ltrFile(p project) string {
	g := p.groups[0]
	names := make([]string, 0, len(g.Realms))
	for _, r := range g.Realms {
		names = append(names, fmt.Sprintf("%q", r.Settings["REALM_NAME"]))
	}
	header := Header + "#\n" + comment(
		"Project \"forever-ltr\": the LTR, this machine's test realms for a deployment that "+
			"runs remotely. Its own login and the realm group "+g.Name+" ("+p.rulesets(g)+": "+strings.Join(names, ", ")+
			"), with their own databases on kind-aws's RDS stand-in; nothing here touches the remote deployment. "+
			"kind-compose.ltr.yml runs it with shared.yml before it, on this machine's kind cluster only (target local): "+
			"make local-up KC_PROJECT=ltr. forever.yml and this project publish the same ports on 127.0.0.1: run one of "+
			"them on this machine at a time.",
	) + "\n"
	return p.text(header, "", nil, "")
}

func find(groups []realms.Group, name string) (realms.Group, bool) {
	for _, g := range groups {
		if g.Name == name && name != "" {
			return g, true
		}
	}
	return realms.Group{}, false
}

// Files are the projects the realm list has: forever.yml always (it needs the live group), ltr.yml when there is an
// LTR group.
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
	main := project{prefix: prefix, groups: []realms.Group{live}, profiled: map[string]bool{}}
	ptr := ""
	if g, ok := find(groups, o.PTRGroup); ok && g.Name != live.Name {
		main.groups = append(main.groups, g)
		main.profiled[g.Name] = true
		ptr = g.Name
	}
	made := []File{{filepath.Join(o.Out, Forever), foreverFile(main, ptr)}}
	if g, ok := find(groups, o.LTRGroup); ok && g.Name != live.Name && g.Name != ptr {
		ltr := project{prefix: prefix, groups: []realms.Group{g}, profiled: map[string]bool{g.Name: true}}
		made = append(made, File{filepath.Join(o.Out, LTR), ltrFile(ltr)})
	}
	return made, nil
}

// Write writes the projects the realm list has, and removes a project file it no longer has.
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
	for _, name := range []string{Forever, LTR} {
		path := filepath.Join(o.Out, name)
		if _, statErr := os.Stat(path); statErr == nil && !written[path] {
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
