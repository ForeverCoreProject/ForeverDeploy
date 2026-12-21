package command

import (
	"path/filepath"

	"github.com/hashicorp/cli"

	"github.com/TrinityForeverCore/ForeverDeploy/internal/realms"
	"github.com/TrinityForeverCore/ForeverDeploy/internal/repo"
)

// RealmsCommand is the realms noun: the kustomizations that follow from a site's realm list.
type RealmsCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsCommand) Synopsis() string {
	return "Write or check the kustomizations that follow from the realm list"
}

// Help implements cli.Command.
func (c *RealmsCommand) Help() string {
	return nounHelp(`
Usage: forever realms <subcommand> [options]

  The realm list is your site's realms/ (README, "Your realms"), or this
  checkout's example realms/ when your site has none. From it follow each realm
  group's and each realm's kustomization: its group (the namespace) and ruleset
  from its directory, its world port from WORLD_PORT, and its name and id (for
  the comment) from REALM_NAME and REALM_ID. A group's game load balancer has
  one port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not
  two levels down) get nothing. So do the login's and the bots', which take the
  settings of the live group's (SITE_LIVE_GROUP's) first realm. The Makefile
  writes them into build/bases/ before every render, diff and apply; 'forever
  gitops write' writes them into the site repo's gitops/bases/.

  A realm runs its FLAVOR (flavors/<flavor>/, forever when unset), and every
  realm of a group the same one. A flavor whose deploy.env says LOGIN=group
  (the upstream TrinityCore flavors) gets its own login server in each of its
  groups, on the group's game load balancer, its own game data prefix, its own
  image and no bots; such a realm is refused until its images have tags.

Subcommands:

    write    Write the kustomizations from the realm list
    check    Say whether they are what write would make
`)
}

// Run implements cli.Command.
func (c *RealmsCommand) Run([]string) int { return cli.RunResultHelp }

// RealmsOptions are realms write's and check's options.
type RealmsOptions struct {
	Site   string `long:"site"`
	Realms string `long:"realms"`
	Out    string `long:"out"`
}

const siteOptionHelp = `
  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.
`

const realmsOptionsHelp = `
Options:
` + siteOptionHelp + `
  -realms=<dir>
    The realm list, instead of the site's.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's build/bases/.
`

func (c *Meta) realmsDirs(name string, args []string) (realms.Options, int) {
	var opts RealmsOptions
	rest, ok := c.Parse(name, &opts, args)
	if !ok {
		return realms.Options{}, 1
	}
	if len(rest) > 0 {
		return realms.Options{}, c.usage(name, "This command takes no arguments.")
	}
	root, err := c.Root()
	if err != nil {
		return realms.Options{}, c.fail("", err)
	}
	siteDir := repo.SiteDir(opts.Site)
	site, err := repo.SiteValues(root, siteDir)
	if err != nil {
		return realms.Options{}, c.fail("", err)
	}
	o := realms.Options{Realms: opts.Realms, Out: opts.Out, Root: root, LiveGroup: site["SITE_LIVE_GROUP"]}
	if o.Realms == "" {
		o.Realms, _ = repo.RealmList(siteDir, root)
	}
	if o.Out == "" {
		o.Out = filepath.Join(root, "build", "bases")
	}
	return o, -1
}

// RealmsWriteCommand writes the kustomizations.
type RealmsWriteCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsWriteCommand) Synopsis() string { return "Write the kustomizations from the realm list" }

// Help implements cli.Command.
func (c *RealmsWriteCommand) Help() string {
	return helpText(`
Usage: forever realms write [options]

  Writes OUT/<group>/ and OUT/<group>/<ruleset>/ for every realm in
  REALMS/<group>/<ruleset>/realm.env, OUT/login/ and OUT/bots/, and removes
  what no realm needs. A file that is already right is left alone. 'make
  realms' runs it, and so does every render, diff and apply.
` + realmsOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmsWriteCommand) Run(args []string) int {
	o, code := c.realmsDirs(cmdRealmsWrite, args)
	if code >= 0 {
		return code
	}
	if _, err := realms.Write(o); err != nil {
		return c.fail("", err)
	}
	return 0
}

// RealmsCheckCommand says whether the kustomizations are current.
type RealmsCheckCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsCheckCommand) Synopsis() string {
	return "Say whether the kustomizations are what write would make"
}

// Help implements cli.Command.
func (c *RealmsCheckCommand) Help() string {
	return helpText(`
Usage: forever realms check [options]

  Prints one line for each file write would write or remove, and exits 1 when
  there is any.
` + realmsOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmsCheckCommand) Run(args []string) int {
	o, code := c.realmsDirs(cmdRealmsCheck, args)
	if code >= 0 {
		return code
	}
	found, err := realms.Differences(o)
	if err != nil {
		return c.fail("", err)
	}
	for _, line := range found {
		c.say(line)
	}
	if len(found) > 0 {
		return 1
	}
	return 0
}
