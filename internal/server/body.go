package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/service"
)

// maxBody is the largest JSON body taken, in bytes; a comment is far
// smaller. Files go to /api/blobs, which takes more.
const maxBody = 2 << 20

// decode reads a request's JSON object into v. An empty body leaves v as it
// is, as an empty object would. A field Spiffa does not know, or of the wrong
// type, is refused.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return decodeUpTo(w, r, v, maxBody)
}

// decodeUpTo is decode for a body of at most most bytes.
func decodeUpTo(w http.ResponseWriter, r *http.Request, v any, most int64) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	if mbe, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return service.OverLimit("body too large", mbe)
	}
	if err != nil {
		return badRequest("the request was cut off")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return bodyError(err)
	}
	// one value and nothing after it
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badRequest("body is not a JSON object")
	}
	return nil
}

// bodyError says what is wrong with a body json.Decoder refused.
func bodyError(err error) error {
	if te, ok := errors.AsType[*json.UnmarshalTypeError](err); ok && te.Field != "" {
		return badRequest("body field " + te.Field + " is not " + jsonKind(te.Type))
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return badRequest("body has an unknown field " + field)
	}
	return badRequest("body is not a JSON object")
}

// jsonKind is what a JSON value must be to fill a field of type t.
func jsonKind(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "a list"
	}
	return "an object"
}

// number reads a path value or query parameter that is a whole number no
// smaller than least, such as a version (1) or an event ID (0), written
// without leading zeros.
func number(name, value string, least int64) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < least || strconv.FormatInt(n, 10) != value {
		return 0, badRequest(name + " must be a whole number of at least " + strconv.FormatInt(least, 10))
	}
	return n, nil
}

// queryNumber is number for a query parameter, which is 0 when it is left
// out.
func queryNumber(r *http.Request, name string, least int64) (int64, error) {
	value := r.URL.Query().Get(name)
	if value == "" {
		return 0, nil
	}
	return number(name, value, least)
}
