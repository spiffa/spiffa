package svc

import (
	"encoding/xml"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Variables are the variables that the file of a service of k, its unit or
// its property list, gives its program.
func (k Kind) Variables(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if k == Launchd {
		return plistStrings(string(data)), nil
	}
	return unitEnvironment(string(data)), nil
}

// unitEnvironment are the variables that a unit's Environment= lines set, as
// spiffa install writes them.
func unitEnvironment(text string) map[string]string {
	variables := map[string]string{}
	for line := range strings.Lines(text) {
		if word, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment="); ok {
			name, value, _ := strings.Cut(unitWordValue(word), "=")
			variables[name] = value
		}
	}
	return variables
}

// Arguments are the program that the file of a service of k, its unit or its
// property list, runs, and the program's arguments.
func (k Kind) Arguments(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if k == Launchd {
		return plistArray(string(data), "ProgramArguments"), nil
	}
	return unitCommand(string(data)), nil
}

// unitWords are the words of a unit's command line, quoted where they need it.
var unitWords = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|\S+`)

// unitCommand are the words of a unit's ExecStart=, as spiffa install writes
// them.
func unitCommand(text string) (words []string) {
	for line := range strings.Lines(text) {
		if command, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok {
			for _, word := range unitWords.FindAllString(command, -1) {
				words = append(words, strings.ReplaceAll(unitWordValue(word), "$$", "$"))
			}
		}
	}
	return words
}

// plistArray are the strings of a property list's array by its key.
func plistArray(text, of string) (values []string) {
	decoder := xml.NewDecoder(strings.NewReader(text))
	key, in := "", false
	for {
		token, err := decoder.Token()
		if err != nil {
			return values
		}
		switch token := token.(type) {
		case xml.StartElement:
			switch token.Name.Local {
			case "key", "string":
				var s string
				if decoder.DecodeElement(&s, &token) != nil {
					return values
				}
				if token.Name.Local == "key" {
					key = s
				} else if in {
					values = append(values, s)
				}
			case "array":
				in = key == of
			}
		case xml.EndElement:
			if token.Name.Local == "array" {
				in = false
			}
		}
	}
}

// unitEscape is a character of a quoted word that unitWord escaped.
var unitEscape = regexp.MustCompile(`\\(x[0-9a-f]{2}|["\\])`)

// unitWordValue is the text of a quoted word.
func unitWordValue(word string) string {
	if quoted, ok := strings.CutPrefix(word, `"`); ok {
		word = unitEscape.ReplaceAllStringFunc(strings.TrimSuffix(quoted, `"`), func(escaped string) string {
			if code, ok := strings.CutPrefix(escaped, `\x`); ok {
				c, _ := strconv.ParseUint(code, 16, 8) // two hex digits
				return string([]byte{byte(c)})
			}
			return escaped[1:]
		})
	}
	return strings.ReplaceAll(word, "%%", "%")
}

// plistStrings are the strings of a property list, by their keys: the variables of its EnvironmentVariables among them.
func plistStrings(text string) map[string]string {
	values := map[string]string{}
	key := ""
	decoder := xml.NewDecoder(strings.NewReader(text))
	for {
		token, err := decoder.Token()
		if err != nil {
			return values
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" && start.Name.Local != "string" {
			continue
		}
		var of string
		if decoder.DecodeElement(&of, &start) != nil {
			return values
		}
		if start.Name.Local == "key" {
			key = of
		} else if key != "" {
			values[key], key = of, ""
		}
	}
}
