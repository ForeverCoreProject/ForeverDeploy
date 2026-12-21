package command

import (
	"path/filepath"

	"github.com/hashicorp/cli"

	"github.com/blairham/ForeverDeploy/internal/realms"
)

// RealmsCommand is the realms noun: k8s/realms/ from realms/.
type RealmsCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsCommand) Synopsis() string { return "Write or check k8s/realms/ from the realm list" }

// Help implements cli.Command.
func (c *RealmsCommand) Help() string {
	return nounHelp(`
Usage: forever realms <subcommand> [options]

  Each realm group's and each realm's kustomization (k8s/realms/) follows from
  the realm list (realms/): its group (the namespace) and ruleset from its
  directory, its world port from WORLD_PORT, and its name and id (for the
  comment) from REALM_NAME and REALM_ID. A group's game load balancer has one
  port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not two
  levels down) get nothing. 'forever realm add' and 'remove' run write.

Subcommands:

    write    Write k8s/realms/ from realms/
    check    Say whether k8s/realms/ is what write would make
`)
}

// Run implements cli.Command.
func (c *RealmsCommand) Run([]string) int { return cli.RunResultHelp }

// RealmsOptions are realms write's and check's options.
type RealmsOptions struct {
	Realms string `long:"realms"`
	Out    string `long:"out"`
}

const realmsOptionsHelp = `
Options:

  -realms=<dir>
    The realm list. Defaults to the checkout's realms/.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's k8s/realms/.
`

func (c *Meta) realmsDirs(name string, args []string) (realmsDir, out, root string, code int) {
	var opts RealmsOptions
	rest, ok := c.Parse(name, &opts, args)
	if !ok {
		return "", "", "", 1
	}
	if len(rest) > 0 {
		return "", "", "", c.usage(name, "This command takes no arguments.")
	}
	root, err := c.Root()
	if err != nil {
		return "", "", "", c.fail("", err)
	}
	realmsDir, out = opts.Realms, opts.Out
	if realmsDir == "" {
		realmsDir = filepath.Join(root, "realms")
	}
	if out == "" {
		out = filepath.Join(root, "k8s", "realms")
	}
	return realmsDir, out, root, -1
}

// RealmsWriteCommand writes k8s/realms/.
type RealmsWriteCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsWriteCommand) Synopsis() string { return "Write k8s/realms/ from realms/" }

// Help implements cli.Command.
func (c *RealmsWriteCommand) Help() string {
	return helpText(`
Usage: forever realms write [options]

  Writes OUT/<group>/ and OUT/<group>/<ruleset>/ for every realm in
  REALMS/<group>/<ruleset>/realm.env, and removes what no realm needs. A file
  that is already right is left alone. 'make realms' runs it.
` + realmsOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmsWriteCommand) Run(args []string) int {
	realmsDir, out, root, code := c.realmsDirs(cmdRealmsWrite, args)
	if code >= 0 {
		return code
	}
	if _, err := realms.Write(realmsDir, out, root); err != nil {
		return c.fail("", err)
	}
	return 0
}

// RealmsCheckCommand says whether k8s/realms/ is current.
type RealmsCheckCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *RealmsCheckCommand) Synopsis() string {
	return "Say whether k8s/realms/ is what write would make"
}

// Help implements cli.Command.
func (c *RealmsCheckCommand) Help() string {
	return helpText(`
Usage: forever realms check [options]

  Prints one line for each file write would write or remove, and exits 1 when
  there is any. 'make realms-check' runs it before every render, diff and
  apply, so a stale kustomization never reaches the cluster.
` + realmsOptionsHelp)
}

// Run implements cli.Command.
func (c *RealmsCheckCommand) Run(args []string) int {
	realmsDir, out, root, code := c.realmsDirs(cmdRealmsCheck, args)
	if code >= 0 {
		return code
	}
	found, err := realms.Differences(realmsDir, out, root)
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
