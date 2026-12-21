package value

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// JSON is v as Python's json.dumps(v) writes it: ", " and ": " between items, keys in their order, and every
// character outside ASCII escaped.
func JSON(v any) string {
	var b strings.Builder
	writeJSON(&b, v, false)
	return b.String()
}

// SortedJSON is json.dumps(v, sort_keys=True): the same, with every mapping's keys sorted. Two objects are the same
// when their SortedJSON is.
func SortedJSON(v any) string {
	var b strings.Builder
	writeJSON(&b, v, true)
	return b.String()
}

func writeJSON(b *strings.Builder, v any, sorted bool) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case string:
		writeString(b, x)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(pyFloat(x))
	case *Map:
		writeObject(b, x, sorted)
	case []any:
		writeArray(b, x, sorted)
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		writeArray(b, items, sorted)
	default:
		panic(fmt.Sprintf("value: no JSON for %T", v))
	}
}

func writeObject(b *strings.Builder, m *Map, sorted bool) {
	keys := append([]string(nil), m.Keys()...)
	if sorted {
		sort.Strings(keys)
	}
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		writeString(b, k)
		b.WriteString(": ")
		val, _ := m.Get(k)
		writeJSON(b, val, sorted)
	}
	b.WriteByte('}')
}

func writeArray(b *strings.Builder, items []any, sorted bool) {
	b.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		writeJSON(b, item, sorted)
	}
	b.WriteByte(']')
}

func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (r >= 0x7f && r < 0x10000):
				fmt.Fprintf(b, `\u%04x`, r)
			case r >= 0x10000:
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}
