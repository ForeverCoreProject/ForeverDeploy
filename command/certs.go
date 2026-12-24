package command

import (
	"path/filepath"
	"strconv"
	"time"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/certs"
	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
)

// CertsOptions are certs' options.
type CertsOptions struct {
	Site  string `long:"site"`
	Days  int    `long:"days"`
	Renew bool   `long:"renew"`
}

// CertsCommand makes the site's login certificates.
type CertsCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *CertsCommand) Synopsis() string {
	return "Make the login server's certificates and their CA in your site"
}

// Help implements cli.Command.
func (c *CertsCommand) Help() string {
	return helpText(`
Usage: forever certs [options]

  Makes your server's own root CA, restricted to *.actual.battle.net, and the
  login server's (bnetserver's) certificate for trinity.actual.battle.net,
  signed by it, in your site folder. 'make certs' runs it, and 'make local-up'
  does when your site has none.

    certs/forever.cert.pem         the forever-certs Secret (make certs-secret)
    certs/forever.key.pem          the forever-certs Secret
    certs/ca/forever_root_ca.crt   the launcher's FOREVER_CA_CERT
    certs/ca/forever_root_ca.key   the CA's key: keep it, never share it

  An existing CA is kept: every launcher is built with it, so a new one means a
  new launcher for every player. An existing server certificate is kept too,
  unless it ends within 30 days or -renew is given. Keep the certs/ folder out
  of git, like secrets.env.

Options:

  -site=<dir>
    Your site folder. Defaults to SITE_DIR, else ~/.config/forever/eks.

  -days=<n>
    The server certificate's lifetime in days. Defaults to 395; at most 398,
    as macOS and the Mac client refuse a longer one.

  -renew
    A new server certificate even when the current one is good.
`)
}

// Run implements cli.Command.
func (c *CertsCommand) Run(args []string) int {
	opts := CertsOptions{Days: certs.ServerDays}
	rest, ok := c.Parse(cmdCerts, &opts, args)
	if !ok {
		return 1
	}
	if len(rest) != 0 {
		return c.usage(cmdCerts, "It takes no arguments.")
	}
	site := repo.SiteDir(opts.Site)
	res, err := certs.Make(site, opts.Days, opts.Renew, time.Now())
	if err != nil {
		return c.fail("", err)
	}
	if res.NewCA {
		c.say("new root CA: " + filepath.Join(site, certs.CACertFile))
		c.say("  every launcher for this server is built with it (ForeverLauncher's FOREVER_CA_CERT)")
	}
	switch {
	case res.NewServer:
		c.say("new server certificate: " + filepath.Join(site, certs.CertFile) +
			" (until " + res.ServerTill.Format(time.DateOnly) + ")")
	default:
		c.say("server certificate still good until " + res.ServerTill.Format(time.DateOnly) +
			" (" + strconv.Itoa(int(time.Until(res.ServerTill).Hours()/24)) + " days); -renew for a new one")
	}
	return 0
}
