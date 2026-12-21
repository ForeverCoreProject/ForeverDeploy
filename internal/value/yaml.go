package value

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// YAML is v as `yq -p=json -o=yaml -P -c .` prints it: yq's own YAML library and settings (two-space indent,
// sequences not indented under their key, no line wrapping), every node in its plain style, so that the emitter
// chooses quoting and literal blocks exactly as yq does.
func YAML(v any) (string, error) {
	var b bytes.Buffer
	d, err := yaml.NewDumper(&b,
		yaml.WithV3Defaults(),
		yaml.WithIndent(2),
		yaml.WithCompactSeqIndent(true),
		yaml.WithLineWidth(-1),
	)
	if err != nil {
		return "", err
	}
	if err := d.Dump(node(v)); err != nil {
		return "", errors.Join(err, d.Close())
	}
	if err := d.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func scalar(tag, text string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: text}
}

func node(v any) *yaml.Node {
	switch x := v.(type) {
	case nil:
		return scalar("!!null", "null")
	case string:
		return scalar("!!str", x)
	case bool:
		return scalar("!!bool", strconv.FormatBool(x))
	case int64:
		return scalar("!!int", strconv.FormatInt(x, 10))
	case int:
		return scalar("!!int", strconv.Itoa(x))
	case float64:
		return scalar("!!float", pyFloat(x))
	case *Map:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			n.Content = append(n.Content, scalar("!!str", k), node(val))
		}
		return n
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range x {
			n.Content = append(n.Content, node(item))
		}
		return n
	case []string:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range x {
			n.Content = append(n.Content, scalar("!!str", item))
		}
		return n
	}
	panic(fmt.Sprintf("value: no YAML for %T", v))
}

// Documents reads every YAML document in text, as `yq -o=json -I=0 .` and then json.loads read them: empty and null
// documents are left out, mappings keep their order, and a scalar is the type its tag resolves to.
func Documents(text []byte) ([]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(text))
	var out []any
	for {
		var n yaml.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		v, err := fromNode(&n)
		if err != nil {
			return nil, err
		}
		if v != nil {
			out = append(out, v)
		}
	}
}

// Document reads one YAML document (a file of one).
func Document(text []byte) (any, error) {
	docs, err := Documents(text)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	return docs[0], nil
}

func fromNode(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil //nolint:nilnil // an empty document is null, as yq reads it
		}
		return fromNode(n.Content[0])
	case yaml.AliasNode:
		return fromNode(n.Alias)
	case yaml.MappingNode:
		m := NewMap()
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := fromNode(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m.Set(n.Content[i].Value, v)
		}
		return m, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := fromNode(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		return fromScalar(n)
	}
	return nil, fmt.Errorf("value: a YAML node of kind %v", n.Kind)
}

func fromScalar(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	case "!!null":
		return nil, nil //nolint:nilnil // null is a value here: JSON's null
	case "!!bool":
		var b bool
		if err := n.Decode(&b); err != nil {
			return nil, err
		}
		return b, nil
	case "!!int":
		var i int64
		if err := n.Decode(&i); err == nil {
			return i, nil
		}
		var f float64
		if err := n.Decode(&f); err != nil {
			return nil, err
		}
		return f, nil
	case "!!float":
		var f float64
		if err := n.Decode(&f); err != nil {
			return nil, err
		}
		return f, nil
	}
	return n.Value, nil
}

// pyFloat is Python's repr of a float.
func pyFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case math.IsNaN(f):
		return "NaN"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if exp := strings.IndexByte(s, 'e'); exp >= 0 {
		// Python writes 1e+16 and 1e-05; Go writes 1e+16 and 1e-05 too, but switches to exponents later
		mant, e := s[:exp], s[exp+1:]
		n, err := strconv.Atoi(e)
		if err != nil {
			return s // FormatFloat's exponent is always a number
		}
		if n >= -4 && n < 16 {
			return strconv.FormatFloat(f, 'f', -1, 64) + dotZero(strconv.FormatFloat(f, 'f', -1, 64))
		}
		return mant + "e" + fmt.Sprintf("%+03d", n)
	}
	return s + dotZero(s)
}

func dotZero(s string) string {
	if strings.ContainsAny(s, ".eEIN") {
		return ""
	}
	return ".0"
}
