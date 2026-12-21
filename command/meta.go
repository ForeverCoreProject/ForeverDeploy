package command

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hashicorp/cli"
	flags "github.com/jessevdk/go-flags"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
)

// Meta is embedded in every command: the UI and the streams.
type Meta struct {
	UI        cli.Ui
	In        io.Reader
	Out       io.Writer
	Err       io.Writer
	unwritten *error
	root      string
}

// Root is the checkout the command works on.
func (m *Meta) Root() (string, error) {
	if m.root != "" {
		return m.root, nil
	}
	return repo.Root()
}

// Parse reads the command's options into opts (nil when it has none), returning the positional arguments.
func (m *Meta) Parse(name string, opts any, args []string) ([]string, bool) {
	p := flags.NewNamedParser(Name+" "+name, flags.PassDoubleDash)
	if opts != nil {
		if _, err := p.AddGroup("Options", "", opts); err != nil {
			m.UI.Error(err.Error())
			return nil, false
		}
	}
	rest, err := p.ParseArgs(normaliseFlags(args))
	if err != nil {
		m.UI.Error(fmt.Sprintf("Error parsing flags: %v", err))
		m.UI.Error(fmt.Sprintf("Run '%s %s -help' for the options.", Name, name))
		return nil, false
	}
	return rest, true
}

// normaliseFlags accepts Nomad's single-dash long options (-site=x) as well as --site; a single letter stays a short
// option.
func normaliseFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if len(a) > 2 && a[0] == '-' && a[1] != '-' && a[2] != '=' {
			a = "-" + a
		}
		out = append(out, a)
	}
	return out
}

// write writes text on w. The first write that fails is kept, and the command then exits 1 however it ended
// (runMeta): what it said did not all arrive.
func (m *Meta) write(w io.Writer, text string) {
	if m.unwritten == nil {
		m.unwritten = new(error)
	}
	if *m.unwritten == nil {
		_, *m.unwritten = io.WriteString(w, text)
	}
}

// say writes one line on stdout.
func (m *Meta) say(line string) { m.write(m.Out, line+"\n") }

// refuse says one sentence on stderr and is the exit code 1. Forever Control shows it as it is.
func (m *Meta) refuse(sentence string) int {
	m.write(m.Err, sentence+"\n")
	return 1
}

// fail says err on stderr, with prefix before it when there is one, and is the exit code 1.
func (m *Meta) fail(prefix string, err error) int { return m.refuse(prefix + err.Error()) }

// usage prints a wrong-arguments error with a pointer to the help.
func (m *Meta) usage(name, msg string) int {
	m.UI.Error(msg)
	m.UI.Error(fmt.Sprintf("For additional help try '%s %s -help'", Name, name))
	return 1
}

// helpText trims a command's help.
func helpText(s string) string { return strings.TrimSpace(s) }

// nounHelp is a noun's own help: its usage and its verbs.
func nounHelp(usage string) string { return helpText(usage) }

var errNoChange = errors.New("Nothing changed.") //nolint:revive,staticcheck // said as a sentence, as it always was
