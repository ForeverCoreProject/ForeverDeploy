package command

import (
	"github.com/hashicorp/cli"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/realm"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/value"
)

// RealmCommand is the realm noun: adding a ruleset to a realm group, or taking one away.
type RealmCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmCommand) Synopsis() string { return "Add a ruleset to a realm group, or take one away" }

// Help implements cli.Command.
func (c *RealmCommand) Help() string {
	return nounHelp(`
Usage: forever realm <subcommand> [options] GROUP/RULESET

  Adds a ruleset to a realm group, or takes one away (README, "Adding and
  removing a ruleset"). plan, add and remove work in your site's realm list
  (-site, or SITE_DIR: its realms/): then commit, open a pull request on the
  site repo, 'make gitops', and deploy as usual. They refuse this checkout's
  example realm list. databases and retire work in a cluster. Forever Control
  runs these same commands.

  plan, add and remove print what they did as one line of JSON. What any of
  them refuses, it says in one sentence on stderr, and exits 1.

Subcommands:

    plan         Say what adding a ruleset would choose
    add          Add a ruleset: write its files
    remove       Take a ruleset's files out
    databases    Before a realm's first deploy: create its databases
    retire       After its removal is merged: delete what still runs
`)
}

// Run implements cli.Command.
func (c *RealmCommand) Run([]string) int { return cli.RunResultHelp }

func (c *Meta) realmTool(site string) (*realm.Tool, int) {
	root, err := c.Root()
	if err != nil {
		return nil, c.fail("", err)
	}
	t, err := realm.New(root, repo.SiteDir(site), c.say)
	if err != nil {
		return nil, c.fail("", err)
	}
	return t, -1
}

func (c *Meta) oneRealm(name string, rest []string) (string, int) {
	if len(rest) != 1 {
		return "", c.usage(name, "It takes one GROUP/RULESET.")
	}
	return rest[0], -1
}

// RealmPlanOptions are realm plan's and add's options.
type RealmPlanOptions struct {
	Type    string `long:"type"    choice:"pve" choice:"pvp" choice:"rp" choice:"rppvp" required:"true"`
	Name    string `long:"name"                                                         required:"true"`
	From    string `long:"from"`
	Context string `long:"context"`
	Site    string `long:"site"`
	Open    bool   `long:"open"`
}

const realmPlanOptionsHelp = `
Options:
` + siteOptionHelp + `
  -type=<pve|pvp|rp|rppvp>
    Its ruleset. Required. A group shows one realm per ruleset card (Normal,
    PvP, Roleplay).

  -name=<name>
    Its name in the realm list: up to 32 letters, digits, spaces and hyphens.
    Required.

  -from=<ruleset>
    The ruleset of the group whose settings it starts with. Defaults to the
    group's first.

  -open
    For every player at once, not only administrators.

  -context=<context>
    Also say whether this cluster has room for it.
`

// wish is what plan or add is asked for, and the realm command for the site it is asked of.
func (c *Meta) wish(name string, args []string) (realm.Wish, *realm.Tool, int) {
	var opts RealmPlanOptions
	rest, ok := c.Parse(name, &opts, args)
	if !ok {
		return realm.Wish{}, nil, 1
	}
	which, code := c.oneRealm(name, rest)
	if code >= 0 {
		return realm.Wish{}, nil, code
	}
	t, code := c.realmTool(opts.Site)
	if code >= 0 {
		return realm.Wish{}, nil, code
	}
	return realm.Wish{
		Realm:   which,
		Type:    opts.Type,
		Name:    opts.Name,
		Source:  opts.From,
		Open:    opts.Open,
		Context: opts.Context,
	}, t, -1
}

func (c *Meta) said(m *value.Map, err error) int {
	if err != nil {
		return c.fail("", err)
	}
	c.say(value.JSON(m))
	return 0
}

// RealmPlanCommand says what adding a ruleset would choose.
type RealmPlanCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmPlanCommand) Synopsis() string { return "Say what adding a ruleset would choose" }

// Help implements cli.Command.
func (c *RealmPlanCommand) Help() string {
	return helpText(`
Usage: forever realm plan -type=<type> -name=<name> [options] GROUP/RULESET

  Says, as JSON, what adding GROUP/RULESET would choose: its realm id and port
  (never one a removed realm had: its characters are still in its databases),
  its database names, and, with -context, whether the group's node has room.
  Changes nothing.
` + realmPlanOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmPlanCommand) Run(args []string) int {
	w, t, code := c.wish(cmdRealmPlan, args)
	if code >= 0 {
		return code
	}
	return c.said(t.Plan(w))
}

// RealmAddCommand adds a ruleset.
type RealmAddCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmAddCommand) Synopsis() string { return "Add a ruleset: write its files" }

// Help implements cli.Command.
func (c *RealmAddCommand) Help() string {
	return helpText(`
Usage: forever realm add -type=<type> -name=<name> [options] GROUP/RULESET

  Plans it, then writes it into your site's realm list: realms/GROUP/RULESET/,
  copied from -from and renamed, with its own id, port and databases. Then it
  writes the kustomizations ('forever realms write', into build/bases/) to see
  that the group and the realm render. Then commit, open a pull request on the
  site repo, 'make gitops', and deploy as usual.
` + realmPlanOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmAddCommand) Run(args []string) int {
	w, t, code := c.wish(cmdRealmAdd, args)
	if code >= 0 {
		return code
	}
	return c.said(t.Add(w))
}

// RealmRemoveCommand takes a ruleset's files out.
type RealmRemoveCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmRemoveCommand) Synopsis() string { return "Take a ruleset's files out" }

// Help implements cli.Command.
func (c *RealmRemoveCommand) Help() string {
	return helpText(`
Usage: forever realm remove [options] GROUP/RULESET

  Takes realms/GROUP/RULESET/ out of your site's realm list, and checks that
  its group still renders without it. It refuses the first realm (it keeps the
  accounts database up to date), a group's last, and the realm a group is named
  after. It stops nothing: after the merge and 'make gitops', deploy the group,
  then 'forever realm retire'.

Options:
` + siteOptionHelp)
}

// RealmRemoveOptions are realm remove's options.
type RealmRemoveOptions struct {
	Site string `long:"site"`
}

// Run implements cli.Command.
func (c *RealmRemoveCommand) Run(args []string) int {
	var opts RealmRemoveOptions
	rest, ok := c.Parse(cmdRealmRemove, &opts, args)
	if !ok {
		return 1
	}
	which, code := c.oneRealm(cmdRealmRemove, rest)
	if code >= 0 {
		return code
	}
	t, code := c.realmTool(opts.Site)
	if code >= 0 {
		return code
	}
	return c.said(t.Remove(which))
}

// RealmClusterOptions are realm databases' and retire's options.
type RealmClusterOptions struct {
	Context string `long:"context" required:"true"`
	Site    string `long:"site"`
	DryRun  bool   `long:"dry-run"`
}

const realmClusterOptionsHelp = `
Options:
` + siteOptionHelp + `
  -context=<context>
    The cluster. Required.

  -dry-run
    Only say what it would do: the cluster checks it, and nothing changes.
`

func (c *Meta) inCluster(name string, args []string, do func(*realm.Tool, string, realm.Cluster) error) int {
	var opts RealmClusterOptions
	rest, ok := c.Parse(name, &opts, args)
	if !ok {
		return 1
	}
	which, code := c.oneRealm(name, rest)
	if code >= 0 {
		return code
	}
	t, code := c.realmTool(opts.Site)
	if code >= 0 {
		return code
	}
	if err := do(t, which, realm.Cluster{Context: opts.Context, DryRun: opts.DryRun}); err != nil {
		return c.fail("", err)
	}
	return 0
}

// RealmDatabasesCommand creates a realm's databases.
type RealmDatabasesCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmDatabasesCommand) Synopsis() string {
	return "Create a realm's databases, before its first deploy"
}

// Help implements cli.Command.
func (c *RealmDatabasesCommand) Help() string {
	return helpText(`
Usage: forever realm databases -context=<context> [options] GROUP/RULESET

  Creates the databases realms/GROUP/RULESET/realm.env names, and those of
  its flavor's flavor.env (an upstream flavor's own AUTH_DB, WORLD_DB and
  HOTFIXES_DB), with a one-shot Job in the login's namespace that has the
  database's admin secret. Run it before the realm's first deploy.
` + realmClusterOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmDatabasesCommand) Run(args []string) int {
	return c.inCluster(cmdRealmDBs, args, (*realm.Tool).Databases)
}

// RealmRetireCommand deletes what still runs of a removed realm.
type RealmRetireCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmRetireCommand) Synopsis() string { return "Delete what still runs of a removed realm" }

// Help implements cli.Command.
func (c *RealmRetireCommand) Help() string {
	return helpText(`
Usage: forever realm retire -context=<context> [options] GROUP/RULESET

  After the realm's removal is merged: stops its world server, takes it off the
  realm list, and deletes what still runs of it. Its databases, with the
  characters, stay.
` + realmClusterOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmRetireCommand) Run(args []string) int {
	return c.inCluster(cmdRealmRetire, args, (*realm.Tool).Retire)
}
