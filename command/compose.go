package command

import (
	"github.com/ForeverCoreProject/ForeverDeploy/internal/compose"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
)

// ComposeOptions are compose's options.
type ComposeOptions struct {
	Site   string `long:"site"`
	Realms string `long:"realms"`
	Out    string `long:"out"`
}

// ComposeCommand writes the kind-compose projects from the realm list.
type ComposeCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *ComposeCommand) Synopsis() string {
	return "Write the kind-compose projects that follow from the realm list"
}

// Help implements cli.Command.
func (c *ComposeCommand) Help() string {
	return helpText(`
Usage: forever compose [options]

  Writes the kind-compose projects (README, "kind-compose") from your site's
  realm list, one per piece, each deployable on its own: OUT/project-login.yml,
  the login of the live group (SITE_LIVE_GROUP) and the PTR group
  (SITE_PTR_GROUP); OUT/project-<group>.yml for each of them (live's is
  project-live.yml); and, when the realm list has an LTR group
  (SITE_LTR_GROUP), OUT/project-ltr-login.yml, its own login, and its group's
  file. A realm's services, image tag names and profile are named by its key:
  its group less what the groups' names share, a dash, its ruleset (ptr-pvp).
  A group's first realm in WORLD_PORT order starts first; its others wait for
  it. A login and the PTR wait for the auth database's updates (wait-auth:
  live's first realm listening). 'make kc-render' runs it.
` + `
Options:
` + siteOptionHelp + `
  -realms=<dir>
    The realm list, instead of the site's.

  -out=<dir>
    Where the projects go. Defaults to the checkout's compose/, beside the
    files they extend.
`)
}

// Run implements cli.Command.
func (c *ComposeCommand) Run(args []string) int {
	var opts ComposeOptions
	rest, ok := c.Parse(cmdCompose, &opts, args)
	if !ok {
		return 1
	}
	if len(rest) > 0 {
		return c.usage(cmdCompose, "This command takes no arguments.")
	}
	root, err := c.Root()
	if err != nil {
		return c.fail("", err)
	}
	siteDir := repo.SiteDir(opts.Site)
	site, err := repo.SiteValues(root, siteDir)
	if err != nil {
		return c.fail("", err)
	}
	realmsDir := opts.Realms
	if realmsDir == "" {
		realmsDir, _ = repo.RealmList(siteDir, root)
	}
	o := compose.Of(root, realmsDir, site)
	if opts.Out != "" {
		o.Out = opts.Out
	}
	if _, err := compose.Write(o); err != nil {
		return c.fail("compose: ", err)
	}
	return 0
}
