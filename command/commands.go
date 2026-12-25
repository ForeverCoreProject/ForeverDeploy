// Package command is the forever command line, laid out as Nomad's is: one type per command, each embedding Meta,
// gathered by Commands into a hashicorp/cli factory.
package command

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/cli"
)

// Name is the command's name.
const Name = "forever"

// Command names.
const (
	cmdRealms        = "realms"
	cmdRealmsWrite   = "realms write"
	cmdRealmsCheck   = "realms check"
	cmdGitops        = "gitops"
	cmdGitopsWrite   = "gitops write"
	cmdGitopsCheck   = "gitops check"
	cmdRealm         = "realm"
	cmdRealmPlan     = "realm plan"
	cmdRealmAdd      = "realm add"
	cmdRealmRemove   = "realm remove"
	cmdRealmDBs      = "realm databases"
	cmdRealmRetire   = "realm retire"
	cmdAuthenticator = "authenticator"
	cmdCompose       = "compose"
	cmdCerts         = "certs"
)

// Commands returns every command by name.
func Commands(meta Meta) map[string]cli.CommandFactory {
	m := func() Meta { return meta }
	return map[string]cli.CommandFactory{
		cmdRealms:        func() (cli.Command, error) { return &RealmsCommand{Meta: m()}, nil },
		cmdRealmsWrite:   func() (cli.Command, error) { return &RealmsWriteCommand{Meta: m()}, nil },
		cmdRealmsCheck:   func() (cli.Command, error) { return &RealmsCheckCommand{Meta: m()}, nil },
		cmdGitops:        func() (cli.Command, error) { return &GitopsCommand{Meta: m()}, nil },
		cmdGitopsWrite:   func() (cli.Command, error) { return &GitopsWriteCommand{Meta: m()}, nil },
		cmdGitopsCheck:   func() (cli.Command, error) { return &GitopsCheckCommand{Meta: m()}, nil },
		cmdRealm:         func() (cli.Command, error) { return &RealmCommand{Meta: m()}, nil },
		cmdRealmPlan:     func() (cli.Command, error) { return &RealmPlanCommand{Meta: m()}, nil },
		cmdRealmAdd:      func() (cli.Command, error) { return &RealmAddCommand{Meta: m()}, nil },
		cmdRealmRemove:   func() (cli.Command, error) { return &RealmRemoveCommand{Meta: m()}, nil },
		cmdRealmDBs:      func() (cli.Command, error) { return &RealmDatabasesCommand{Meta: m()}, nil },
		cmdRealmRetire:   func() (cli.Command, error) { return &RealmRetireCommand{Meta: m()}, nil },
		cmdAuthenticator: func() (cli.Command, error) { return &AuthenticatorCommand{Meta: m()}, nil },
		cmdCompose:       func() (cli.Command, error) { return &ComposeCommand{Meta: m()}, nil },
		cmdCerts:         func() (cli.Command, error) { return &CertsCommand{Meta: m()}, nil },
	}
}

// commonCommands lead the top-level help.
var commonCommands = []string{cmdRealms, cmdRealm, cmdGitops}

// Run runs the command line with the process's streams.
func Run(args []string) int {
	return RunCustom(args, os.Stdin, os.Stdout, os.Stderr)
}

// RunCustom runs the command line with the given streams. Tests use it.
func RunCustom(args []string, in io.Reader, out, errOut io.Writer) int {
	return runMeta(Meta{}, args, in, out, errOut)
}

func runMeta(meta Meta, args []string, in io.Reader, out, errOut io.Writer) int {
	meta.UI = &cli.BasicUi{Reader: in, Writer: out, ErrorWriter: errOut}
	meta.In, meta.Out, meta.Err = in, out, errOut
	var unwritten error
	meta.unwritten = &unwritten
	c := &cli.CLI{
		Name:        Name,
		Args:        args,
		Commands:    Commands(meta),
		HelpFunc:    topHelp,
		HelpWriter:  out,
		ErrorWriter: errOut,
	}
	code, err := c.Run()
	if err != nil {
		meta.UI.Error("Error executing CLI: " + err.Error())
		return 1
	}
	if unwritten != nil {
		return 1
	}
	return code
}

func topHelp(commands map[string]cli.CommandFactory) string {
	var b strings.Builder
	b.WriteString("Usage: forever [-help] <command> [args]\n\n")
	b.WriteString(styles.title.Render("forever") + ": the tools of the ForeverDeploy checkout. Run them from inside it\n")
	b.WriteString("(the Makefile runs them as `go run ./cmd/forever`).\n")
	var other []string
	for n := range commands {
		if !slices.Contains(commonCommands, n) && !strings.Contains(n, " ") {
			other = append(other, n)
		}
	}
	sort.Strings(other)
	helpList(&b, commands, "Common commands", commonCommands)
	helpList(&b, commands, "Other commands", other)
	return b.String()
}

func helpList(b *strings.Builder, commands map[string]cli.CommandFactory, title string, names []string) {
	b.WriteString("\n" + styles.heading.Render(title+":") + "\n")
	width := 0
	for _, n := range names {
		width = max(width, len(n))
	}
	for _, n := range names {
		c, err := commands[n]()
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "    %-*s    %s\n", width, n, c.Synopsis())
	}
}
