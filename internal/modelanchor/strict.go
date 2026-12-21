package modelanchor

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// StrictFault decodes raw into v, a pointer to a struct, and says what
// keeps raw from being v's shape, "" for nothing: a field v lacks or a
// value of the wrong type, as Go's decoder finds them, and what that
// decoder takes but reads otherwise than the page and every other reader
// of the stored JSON (exactNames).
func StrictFault(raw json.RawMessage, v any) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && te.Field != "" {
			return te.Field + " is the wrong type of value"
		}
		return strings.TrimPrefix(err.Error(), "json: ")
	}
	return exactNames(json.NewDecoder(bytes.NewReader(raw)), reflect.TypeOf(v), "")
}

// exactNames is what Go's decoder takes in the JSON value dec reads next,
// decoded into a value of type t, but reads otherwise than the page, the
// service's exact lookups (its pinWithHash and withDataHashes) and every
// other reader of the stored JSON, "" for nothing; at is the value's path,
// such as pins[0].pin. Go matches a field's name in any letters
// ("MESHHASH" is meshHash to it, and no field to the page), so each field
// is named in its own letters; and it merges a name given twice in one
// object into one value, where the page takes the last, so each name is
// given once. A map's keys and the names in a free value (a
// json.RawMessage) are any names, each once. (encoding/json/v2 refuses
// both by default, but Go 1.27 has it only behind GOEXPERIMENT=jsonv2.)
func exactNames(dec *json.Decoder, t reflect.Type, at string) string {
	token, err := dec.Token()
	if err != nil {
		return strings.TrimPrefix(err.Error(), "json: ")
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		t = nil // a free value
	}
	switch token {
	case json.Delim('['):
		var item reflect.Type
		if t != nil && t.Kind() == reflect.Slice {
			item = t.Elem()
		}
		for i := 0; dec.More(); i++ {
			if wrong := exactNames(dec, item, fmt.Sprintf("%s[%d]", at, i)); wrong != "" {
				return wrong
			}
		}
	case json.Delim('{'):
		given := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return strings.TrimPrefix(err.Error(), "json: ")
			}
			name := key.(string)
			path := strings.TrimPrefix(at+"."+name, ".")
			if given[name] {
				return path + ": give it once"
			}
			given[name] = true
			var value reflect.Type
			switch {
			case t == nil: // a free value's name
			case t.Kind() == reflect.Map:
				value = t.Elem()
			case t.Kind() == reflect.Struct:
				field, own := fieldNamed(t, name)
				switch own {
				case name:
					value = field
				case "":
					return fmt.Sprintf("unknown field %q", name)
				default:
					return path + ": write it " + own
				}
			}
			if wrong := exactNames(dec, value, path); wrong != "" {
				return wrong
			}
		}
	default:
		return "" // a string, a number, true, false or null
	}
	if _, err := dec.Token(); err != nil { // the closing ] or }
		return strings.TrimPrefix(err.Error(), "json: ")
	}
	return ""
}

// fieldNamed is the type and the JSON name of the field of struct type t
// that Go's decoder fills for name, which may be in other letters; "" for
// none.
func fieldNamed(t reflect.Type, name string) (reflect.Type, string) {
	for f := range t.Fields() {
		own, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if own = cmp.Or(own, f.Name); f.IsExported() && own != "-" && strings.EqualFold(own, name) {
			return f.Type, own
		}
	}
	return nil, ""
}
