package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// editSessionStart is settings with its hooks.SessionStart array changed by
// edit, indented as Claude Code writes it. Every other member stays as
// written, in its place; a SessionStart or hooks left empty goes.
func editSessionStart(settings []byte, edit func([]json.RawMessage) []json.RawMessage) ([]byte, error) {
	if len(bytes.TrimSpace(settings)) == 0 {
		settings = []byte("{}")
	}
	root, err := members(settings)
	if err != nil {
		return nil, err
	}
	hooks, err := members(get(root, "hooks", "{}"))
	if err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(get(hooks, "SessionStart", "[]"), &entries); err != nil {
		return nil, fmt.Errorf("hooks.SessionStart: %w", err)
	}
	entries = edit(entries)
	if len(entries) == 0 {
		hooks = del(hooks, "SessionStart")
	} else {
		hooks = set(hooks, "SessionStart", array(entries))
	}
	if len(hooks) == 0 {
		root = del(root, "hooks")
	} else {
		root = set(root, "hooks", object(hooks))
	}
	var compact, out bytes.Buffer
	if err := json.Compact(&compact, object(root)); err != nil {
		return nil, err
	}
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// member is one member of a JSON object, its value as written.
type member struct {
	name  string
	value json.RawMessage
}

// members are the members of the JSON object data, in their order.
func members(data []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var ms []member
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		ms = append(ms, member{name.(string), value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return ms, nil
}

// noMembers tells whether data is a JSON object without members.
func noMembers(data []byte) bool {
	ms, err := members(data)
	return err == nil && len(ms) == 0
}

// object is the JSON object of ms, its values as written.
func object(ms []member) []byte {
	var b, name bytes.Buffer
	enc := json.NewEncoder(&name)
	enc.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		name.Reset()
		_ = enc.Encode(m.name) // a string always encodes
		b.Write(bytes.TrimSuffix(name.Bytes(), []byte("\n")))
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// array is the JSON array of values, as written.
func array(values []json.RawMessage) []byte {
	b := []byte{'['}
	for i, v := range values {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, v...)
	}
	return append(b, ']')
}

// get is the value of the member name, else none.
func get(ms []member, name, none string) []byte {
	if i := slices.IndexFunc(ms, func(m member) bool { return m.name == name }); i >= 0 {
		return ms[i].value
	}
	return []byte(none)
}

// set gives the member name value, in its place, or last when it is new.
func set(ms []member, name string, value []byte) []member {
	if i := slices.IndexFunc(ms, func(m member) bool { return m.name == name }); i >= 0 {
		ms[i].value = value
		return ms
	}
	return append(ms, member{name, value})
}

func del(ms []member, name string) []member {
	return slices.DeleteFunc(ms, func(m member) bool { return m.name == name })
}
