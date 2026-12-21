package command

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/TrinityForeverCore/ForeverDeploy/internal/authenticator"
	"github.com/TrinityForeverCore/ForeverDeploy/internal/repo"
)

// AuthenticatorOptions are authenticator's options.
type AuthenticatorOptions struct {
	Context   string `long:"context"   required:"true"`
	Namespace string `long:"namespace"`
}

// AuthenticatorCommand sets up an authenticator on an administrator's account.
type AuthenticatorCommand struct{ Meta }

// Synopsis implements cli.Command.
func (c *AuthenticatorCommand) Synopsis() string {
	return "Set up an authenticator on an administrator's account"
}

// Help implements cli.Command.
func (c *AuthenticatorCommand) Help() string {
	return helpText(`
Usage: forever authenticator -context=<context> [options] EMAIL

  Sets up an authenticator on an administrator's account, which the admin page
  (k8s/admin) requires. 'make authenticator EMAIL=<account e-mail>' runs it.

  Needs access to the cluster, so a password alone can never add one. It prints
  a key for an authenticator app, asks for the app's code, and only then saves
  the key. It refuses an account that is not an administrator on all realms,
  and one that already has an authenticator. The key goes to the database
  through the website's pod on stdin: it is in no Kubernetes object, no command
  line and no log.

  An account with an authenticator cannot sign in to the launcher: use an
  account kept for administration.

Options:

  -context=<context>
    The cluster. Required.

  -namespace=<namespace>
    The login's namespace, where the website runs. Defaults to
    SITE_LOGIN_NAMESPACE: your site's (SITE_DIR), else site.defaults.env's.
`)
}

// Run implements cli.Command.
func (c *AuthenticatorCommand) Run(args []string) int {
	var opts AuthenticatorOptions
	rest, ok := c.Parse(cmdAuthenticator, &opts, args)
	if !ok {
		return 1
	}
	if len(rest) != 1 {
		return c.usage(cmdAuthenticator, "It takes one EMAIL.")
	}
	if opts.Namespace == "" {
		namespace, err := c.loginNamespace()
		if err != nil {
			return c.fail("", err)
		}
		opts.Namespace = namespace
	}
	if f, ok := c.In.(*os.File); !ok || !isatty.IsTerminal(f.Fd()) {
		return c.refuse("Run this in a terminal: it shows a secret key and asks for a code.")
	}
	// Ctrl-C at a prompt changes nothing, and says so
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	go func() {
		if _, ok := <-interrupt; ok {
			os.Exit(c.fail("\n", errNoChange))
		}
	}()
	err := authenticator.SetUp(strings.ToUpper(strings.TrimSpace(rest[0])),
		authenticator.RemoteCall(opts.Context, opts.Namespace), terminal(c.In, c.Out, c.say))
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errNoChange
		}
		return c.fail("", err)
	}
	return 0
}

// loginNamespace is the site's SITE_LOGIN_NAMESPACE (SITE_DIR's site.env over site.defaults.env).
func (c *AuthenticatorCommand) loginNamespace() (string, error) {
	root, err := c.Root()
	if err != nil {
		return "", err
	}
	site, err := repo.SiteValues(root, repo.SiteDir(""))
	if err != nil {
		return "", err
	}
	if site["SITE_LOGIN_NAMESPACE"] == "" {
		return "", errors.New("no SITE_LOGIN_NAMESPACE in site.env or site.defaults.env: give -namespace")
	}
	return site["SITE_LOGIN_NAMESPACE"], nil
}

// terminal asks and says on the terminal, as Python's input() and print() did.
func terminal(in io.Reader, out io.Writer, say func(string)) authenticator.IO {
	lines := bufio.NewReader(in)
	return authenticator.IO{
		Ask: func(prompt string) (string, error) {
			if _, err := io.WriteString(out, prompt); err != nil {
				return "", err
			}
			line, err := lines.ReadString('\n')
			if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
				return "", err
			}
			return strings.TrimRight(line, "\r\n"), nil
		},
		Say: say,
		Now: func() float64 { return float64(time.Now().UnixNano()) / 1e9 },
	}
}
