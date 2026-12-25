package command

import (
	"github.com/hashicorp/cli"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/gitops"
)

// GitopsCommand is the gitops noun: what Argo CD and Kargo read, in a site repo.
type GitopsCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *GitopsCommand) Synopsis() string {
	return "Write or check a site repo's Argo CD and Kargo files"
}

// Help implements cli.Command.
func (c *GitopsCommand) Help() string {
	return nounHelp(`
Usage: forever gitops <subcommand> [options]

  Writes what Argo CD and Kargo read into your private site repo (README,
  "Deploying with Argo CD and Kargo"). An overlay is one of this repo's
  kustomizations, from the submodule, plus your values for its SITE_* tokens.
  Each value is a patch that first tests for the token: a patch that no longer
  fits fails the build instead of writing to the wrong field.

Subcommands:

    write    Write the site repo's gitops/
    check    Render every overlay and compare it with make render
`)
}

// Run implements cli.Command.
func (c *GitopsCommand) Run([]string) int { return cli.RunResultHelp }

// GitopsWriteOptions are gitops write's options.
type GitopsWriteOptions struct {
	Site string `long:"site"`
	Ref  string `long:"ref"  default:"origin/main"`
}

// GitopsWriteCommand writes the site repo's gitops/.
type GitopsWriteCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *GitopsWriteCommand) Synopsis() string { return "Write the site repo's gitops/" }

// Help implements cli.Command.
func (c *GitopsWriteCommand) Help() string {
	return helpText(`
Usage: forever gitops write -site=<dir> [options]

  Writes DIR/gitops/: this repo at a commit (a submodule), an overlay per app,
  the Argo CD applications and the Kargo project. Run it again after a change
  to this repo or to site.env. World server versions already in the overlays
  are kept (Kargo moves those); everything else, the login's and the bot
  bridges' versions too, is written again. 'make gitops' runs it, then check.

Options:

  -site=<dir>
    Your private site repo. Required.

  -ref=<commit>
    The commit of this repo to deploy; it must be pushed. Defaults to
    origin/main.
`)
}

// Run implements cli.Command.
func (c *GitopsWriteCommand) Run(args []string) int {
	var opts GitopsWriteOptions
	rest, ok := c.Parse(cmdGitopsWrite, &opts, args)
	if !ok {
		return 1
	}
	if opts.Site == "" || len(rest) > 0 {
		return c.usage(cmdGitopsWrite, "It takes -site=<dir> and no arguments.")
	}
	root, err := c.Root()
	if err != nil {
		return c.fail("gitops: ", err)
	}
	if err := gitops.Write(root, opts.Site, opts.Ref, c.say); err != nil {
		return c.fail("gitops: ", err)
	}
	return 0
}

// GitopsCheckOptions are gitops check's options.
type GitopsCheckOptions struct {
	Site string `long:"site"`
}

// GitopsCheckCommand compares the overlays with make render.
type GitopsCheckCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *GitopsCheckCommand) Synopsis() string {
	return "Render every overlay and compare it with make render"
}

// Help implements cli.Command.
func (c *GitopsCheckCommand) Help() string {
	return helpText(`
Usage: forever gitops check -site=<dir>

  Renders every overlay in DIR/gitops/apps/ and compares it with what
  'make render' gives for the same commit and site.env (world server versions
  apart), one line each. Exits 1 when any differs. 'make gitops-check' runs it.

Options:

  -site=<dir>
    Your private site repo. Required.
`)
}

// Run implements cli.Command.
func (c *GitopsCheckCommand) Run(args []string) int {
	var opts GitopsCheckOptions
	rest, ok := c.Parse(cmdGitopsCheck, &opts, args)
	if !ok {
		return 1
	}
	if opts.Site == "" || len(rest) > 0 {
		return c.usage(cmdGitopsCheck, "It takes -site=<dir> and no arguments.")
	}
	root, err := c.Root()
	if err != nil {
		return c.fail("gitops: ", err)
	}
	if err := gitops.Check(root, opts.Site, c.say); err != nil {
		return c.fail("gitops: ", err)
	}
	return 0
}
