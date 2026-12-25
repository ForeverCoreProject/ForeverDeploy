package command

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/cli"
)

// optionsOf maps each command to its options struct. Help is hand-written, as Nomad's is, so this table is what keeps
// it honest: TestHelpListsEveryOption fails when an option is missing from the help, and
// TestEveryOptionsTypeIsChecked fails when a new options type is missing from this table.
var optionsOf = map[string]any{
	cmdRealmsWrite:   RealmsOptions{},
	cmdRealmsCheck:   RealmsOptions{},
	cmdGitopsWrite:   GitopsWriteOptions{},
	cmdGitopsCheck:   GitopsCheckOptions{},
	cmdRealmPlan:     RealmPlanOptions{},
	cmdRealmAdd:      RealmPlanOptions{},
	cmdRealmRemove:   RealmRemoveOptions{},
	cmdRealmDBs:      RealmClusterOptions{},
	cmdRealmRetire:   RealmClusterOptions{},
	cmdAuthenticator: AuthenticatorOptions{},
	cmdCompose:       ComposeOptions{},
	cmdCerts:         CertsOptions{},
}

func command(t *testing.T, name string) cli.Command {
	t.Helper()
	f, ok := Commands(Meta{UI: cli.NewMockUi()})[name]
	if !ok {
		t.Fatalf("no command %q", name)
	}
	c, err := f()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestHelpListsEveryOption(t *testing.T) {
	for name, opts := range optionsOf {
		help := command(t, name).Help()
		typ := reflect.TypeOf(opts)
		for i := range typ.NumField() {
			long := typ.Field(i).Tag.Get("long")
			if long != "" && !strings.Contains(help, "-"+long) {
				t.Errorf("%s: option -%s is not in its help", name, long)
			}
		}
	}
}

func TestEveryOptionsTypeIsChecked(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, o := range optionsOf {
		listed[reflect.TypeOf(o).Name()] = true
	}
	found := 0
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || !strings.HasSuffix(ts.Name.Name, "Options") {
				return true
			}
			found++
			if !listed[ts.Name.Name] {
				t.Errorf("%s (%s) is not in optionsOf, so nothing checks its help", ts.Name.Name, f)
			}
			return true
		})
	}
	// The guard must be able to fire: it has to have seen the types it is guarding.
	if found < len(listed) {
		t.Fatalf("found %d options types in the source, fewer than the %d listed: the scan is broken", found, len(listed))
	}
}

func TestEveryCommandDescribesItself(t *testing.T) {
	for name := range Commands(Meta{UI: cli.NewMockUi()}) {
		c := command(t, name)
		if c.Synopsis() == "" {
			t.Errorf("%s has no synopsis", name)
		}
		if !strings.Contains(c.Help(), "Usage: forever "+name) {
			t.Errorf("%s: help has no usage line for itself", name)
		}
	}
}

func TestCLIReferenceIsCurrent(t *testing.T) {
	if os.Getenv("UPDATE_CLI_REFERENCE") != "" {
		if err := os.WriteFile("../docs/cli.md", []byte(Reference()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile("../docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(have) != Reference() {
		t.Error("docs/cli.md is out of date: run make docs")
	}
}

type result struct {
	out, err string
	code     int
}

// run runs the command line on the checkout at root.
func run(t *testing.T, root string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runMeta(Meta{root: root}, args, strings.NewReader(""), &out, &errOut)
	return result{out.String(), errOut.String(), code}
}

// site is a site whose realm list has one realm group, wow-forever-ptr; SITE_DIR is cleared, so only -site names it.
func site(t *testing.T) string {
	t.Helper()
	t.Setenv("SITE_DIR", "")
	dir := t.TempDir()
	env := filepath.Join(dir, "realms", "wow-forever-ptr", "normal", "realm.env")
	if err := os.MkdirAll(filepath.Dir(env), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env, []byte("REALM_ID=80\nREALM_TYPE=pve\nWORLD_PORT=8095\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Forever Control shows what the realm command refuses as it is: one sentence on stderr, nothing on stdout, exit 1.
func TestARefusalIsOneSentenceOnStderr(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "realm", "plan", "--site="+site(t), "--type=pvp", "--name=a'b", "--", "wow-forever-ptr/y")
	if r.code != 1 || r.out != "" || r.err != "A name is up to 32 letters, digits, spaces and hyphens.\n" {
		t.Errorf("got code %d, stdout %q, stderr %q", r.code, r.out, r.err)
	}
}

// Without a site's realm list, the realm command refuses to change this repo's example. It runs in a copy of the
// checkout's example, so a broken refusal changes the copy, never this repo.
func TestWithoutASiteTheRealmCommandRefuses(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "realms"), os.DirFS(filepath.Join("..", "realms"))); err != nil {
		t.Fatal(err)
	}
	defaults, err := os.ReadFile(filepath.Join("..", "site.defaults.env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "site.defaults.env"), defaults, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SITE_DIR", "")
	for _, args := range [][]string{
		{"realm", "add", "--type=pvp", "--name=X", "--", "wow-forever-live/pvp"},
		{"realm", "remove", "wow-forever-live/normal"},
	} {
		r := run(t, root, args...)
		if r.code != 1 || !strings.HasPrefix(r.err, "Your site has no realm list") {
			t.Errorf("%v: got code %d, stderr %q", args, r.code, r.err)
		}
	}
	// SITE_DIR names the site as -site does
	t.Setenv("SITE_DIR", site(t))
	r := run(t, root, "realm", "plan", "--type=pvp", "--name=a'b", "--", "wow-forever-ptr/y")
	if r.err != "A name is up to 32 letters, digits, spaces and hyphens.\n" {
		t.Errorf("with SITE_DIR: stderr %q", r.err)
	}
}

// A name that looks like an option stays a name: Forever Control passes every value as -name=<value>.
func TestAValueIsNeverTakenForAnOption(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	r := run(t, root, "realm", "plan", "--site="+site(t), "--type=pvp", "--name=--open", "--", "wow-forever-ptr/y")
	if r.code != 1 || r.err != "A name is up to 32 letters, digits, spaces and hyphens.\n" {
		t.Errorf("got code %d, stderr %q", r.code, r.err)
	}
}

type brokenPipe struct{}

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// What a command says and could not write fails it, as Python's print did.
func TestAWriteThatFailsIsKept(t *testing.T) {
	m := Meta{Out: brokenPipe{}, Err: brokenPipe{}}
	m.say("one")
	if m.unwritten == nil || *m.unwritten == nil {
		t.Fatal("a failed write was let go")
	}
}

// The authenticator's namespace is the site's login namespace, else the default's.
func TestAuthenticatorNamespaceIsTheSites(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "site.defaults.env"),
		[]byte("SITE_LOGIN_NAMESPACE=default-login\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	c := &AuthenticatorCommand{Meta: Meta{root: root}}
	t.Setenv("SITE_DIR", "")
	if ns, err := c.loginNamespace(); err != nil || ns != "default-login" {
		t.Errorf("without a site: %q, %v", ns, err)
	}
	site := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(site, "site.env"),
		[]byte("SITE_LOGIN_NAMESPACE=acme-login\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SITE_DIR", site)
	if ns, err := c.loginNamespace(); err != nil || ns != "acme-login" {
		t.Errorf("with a site: %q, %v", ns, err)
	}
}
