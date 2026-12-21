package value

import (
	"os/exec"
	"strings"
	"testing"
)

// awkward are strings whose quoting the emitter decides: each must come out as yq writes it.
var awkward = []string{
	"", "plain", "true", "false", "yes", "no", "on", "off", "null", "~", "10", "010", "0x1F", "1e3", ".5", "-1",
	"2001-12-14", "a: b", "a:b", "- x", "-x", "#x", "a #b", "x#", "@x", "`x", "*x", "&x", "!x", "%x", "|x", ">x",
	">=0.1.0-0", "'q'", `"dq"`, "multi\nline\n", "no final newline\nhere", "  lead", "trail  ", "a\tb", "é ü",
	"${{ imageFrom('r/x').Tag }}", "[x]", "{x}", "?x", ",x", "x,y", "tcp:SITE_DB_HOST:3306", "$patch", "\n",
	"- op: test\n  path: /a\n  value: x\n",
}

func sample() *Map {
	list := make([]any, 0, len(awkward))
	for _, s := range awkward {
		list = append(list, NewMap("key", s))
	}
	keys := NewMap()
	for _, s := range awkward {
		keys.Set(s, s)
	}
	return NewMap(
		"apiVersion", "v1", "count", int64(10), "on", true, "off", false, "none", nil,
		"empty", NewMap(), "nothing", []any{}, "strings", list, "keys", keys,
		"nested", []any{[]any{"a", NewMap("b", []any{int64(1), "2"})}},
		"long", strings.Repeat("word ", 40),
	)
}

func yq(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("yq"); err != nil {
		t.Skip("no yq to compare with")
	}
	cmd := exec.Command("yq", args...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("yq %v: %v", args, err)
	}
	return string(out)
}

// The writer is byte for byte what the Python tools got from `yq -p=json -o=yaml -P -c .`.
func TestYAMLIsWhatYqWrites(t *testing.T) {
	v := sample()
	got, err := YAML(v)
	if err != nil {
		t.Fatal(err)
	}
	want := yq(t, JSON(v), "-p=json", "-o=yaml", "-P", "-c", ".")
	if got != want {
		t.Errorf("YAML differs from yq's.\n--- got\n%s\n--- yq\n%s", got, want)
	}
	if !strings.Contains(got, "\n- key: ") {
		t.Errorf("sequences are indented under their key:\n%s", got)
	}
}

// Reading YAML gives what `yq -o=json -I=0 .` and json.loads gave, keys in order.
func TestDocumentsAreWhatYqReads(t *testing.T) {
	text := "a: 1\nb: '1'\nc: [x, 2.5, true, null]\nd: {z: 1, y: 2}\ne: 2001-12-14\n---\n---\nf: 0x10\n"
	docs, err := Documents([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(docs))
	for _, d := range docs {
		got = append(got, JSON(d))
	}
	lines := strings.Split(strings.TrimSpace(yq(t, text, "-o=json", "-I=0", ".")), "\n")
	var want []string
	for _, l := range lines {
		if l != "" && l != "null" {
			want = append(want, l)
		}
	}
	// yq writes JSON without spaces; json.dumps puts one after each separator
	for i := range want {
		want[i] = strings.NewReplacer(`,`, `, `, `":`, `": `).Replace(want[i])
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nyq\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// json.dumps: its separators, and every character outside ASCII escaped.
func TestJSONIsWhatPythonWrites(t *testing.T) {
	v := NewMap("realm", "g/r", "id", int64(83), "open", false, "room", "", "x", "é\"\\\n\x7f😀", "l", []any{nil, 1.5})
	want := `{"realm": "g/r", "id": 83, "open": false, "room": "", "x": "\u00e9\"\\\n\u007f\ud83d\ude00", "l": [null, 1.5]}`
	if got := JSON(v); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := SortedJSON(
		NewMap("b", int64(1), "a", NewMap("d", "", "c", "")),
	); got != `{"a": {"c": "", "d": ""}, "b": 1}` {
		t.Errorf("sorted: %s", got)
	}
}
