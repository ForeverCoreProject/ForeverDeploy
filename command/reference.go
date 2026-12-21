package command

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/cli"
)

// Reference is docs/cli.md: every command's help, as the binary prints it. It is generated, so it cannot drift from
// the commands; TestCLIReferenceIsCurrent fails when the file is out of date, and `make docs` rewrites it.
func Reference() string {
	cmds := Commands(Meta{UI: cli.NewMockUi()})
	names := make([]string, 0, len(cmds))
	for n := range cmds {
		names = append(names, n)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("# Command reference\n\n")
	b.WriteString("<!-- Generated from the commands' own help by `make docs`. Do not edit by hand. -->\n\n")
	b.WriteString("```\ngo run ./cmd/forever <command> [options] [args]\n```\n\n")
	b.WriteString(
		"Options take one dash or two (`-site`, `--site`). Errors go to standard error and the exit code is 1.\n\n",
	)
	b.WriteString("| Command | What it does |\n| --- | --- |\n")
	for _, n := range names {
		c, err := cmds[n]()
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "| [`%s`](#%s) | %s |\n", n, strings.ReplaceAll(n, " ", "-"), c.Synopsis())
	}
	for _, n := range names {
		c, err := cmds[n]()
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s.\n\n```text\n%s\n```\n", n, c.Synopsis(), strings.TrimSpace(c.Help()))
	}
	return b.String()
}
