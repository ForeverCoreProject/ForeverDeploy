// Package value holds JSON-shaped data whose mappings keep their key order, and writes it the way the tools always
// have: YAML as `yq -p=json -o=yaml -P -c` prints it, and JSON as Python's json.dumps does.
//
// The order matters. Kargo edits the overlays the gitops command writes, so their keys must not move from one run to
// the next, and the order of an overlay's JSON-patch operations follows the order of the keys in the object rendered
// from this repo.
//
// A value is a string, an int64, a float64, a bool, nil, a *Map or a []any.
package value

import (
	"fmt"
	"strings"
)

// Map is a mapping that keeps its keys in the order they were first set.
type Map struct {
	vals map[string]any
	keys []string
}

// NewMap makes a Map from key, value pairs, in that order.
func NewMap(pairs ...any) *Map {
	m := &Map{vals: map[string]any{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		k, ok := pairs[i].(string)
		if !ok {
			panic(fmt.Sprintf("value.NewMap: key %v is not a string", pairs[i]))
		}
		m.Set(k, pairs[i+1])
	}
	return m
}

// Set sets key to v. A key already there keeps its place.
func (m *Map) Set(key string, v any) {
	if m.vals == nil {
		m.vals = map[string]any{}
	}
	if _, ok := m.vals[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.vals[key] = v
}

// Get is the value of key, and whether there is one.
func (m *Map) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.vals[key]
	return v, ok
}

// Has says whether key is set.
func (m *Map) Has(key string) bool {
	_, ok := m.Get(key)
	return ok
}

// Keys are the keys in order.
func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return m.keys
}

// Len is the number of keys.
func (m *Map) Len() int { return len(m.Keys()) }

// String is the value of key when it is a string, else "".
func (m *Map) String(key string) string {
	v, _ := m.Get(key)
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// Map is the value of key when it is a mapping, else nil.
func (m *Map) Map(key string) *Map {
	v, _ := m.Get(key)
	return AsMap(v)
}

// List is the value of key when it is a list, else nil.
func (m *Map) List(key string) []any {
	v, _ := m.Get(key)
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

// AsMap is v when it is a mapping, else nil (on which every method of Map works, as an empty one).
func AsMap(v any) *Map {
	if m, ok := v.(*Map); ok {
		return m
	}
	return nil
}

// Truthy says what Python's bool() says of a JSON value.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case *Map:
		return x.Len() > 0
	case []any:
		return len(x) > 0
	}
	return true
}

// Str is Python's str() of a JSON value as these tools meet them: strings as they are, numbers and booleans spelled
// as Python spells them.
func Str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return fmt.Sprint(x)
	case float64:
		return pyFloat(x)
	}
	var b strings.Builder
	writeJSON(&b, v, false)
	return b.String()
}
