package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// the one line the version comes from; [ \t] rather than \s, so the
	// value is never read from the next line
	versionLine = regexp.MustCompile(`(?m)^VERSION[ \t]*\?=[ \t]*(\S+)[ \t]*$`)
	// any line that sets VERSION: a second one would override or shadow the
	// ?= line, and the version would have two sources
	versionAssignment = regexp.MustCompile(`(?m)^(?:(?:override|export)[ \t]+)*VERSION[ \t]*(?:\?|:{1,3}|\+|!)?=`)

	// SemVer 2.0 without build metadata, which a release version never has
	semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?$`)

	// the target of an inline link or image, [text](target "title"), and of
	// a link reference definition, [label]: target
	inlineLink    = regexp.MustCompile(`\]\([ \t]*([^\s()<>]+)`)
	referenceLink = regexp.MustCompile(`(?m)^ {0,3}\[[^\]]+\]:[ \t]*([^\s<>]+)`)
	hasScheme     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

	githubRemote = regexp.MustCompile(`^(?:(?:https?|ssh|git)://(?:[^@/]+@)?github\.com(?::\d+)?/|(?:[^@/:]+@)?github\.com:)` +
		`([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)
	ownerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
)

// readVersion returns the version in the Makefile's VERSION ?= line, the one
// source of the release version.
func readVersion(makefile string) (string, error) {
	makefile = strings.ReplaceAll(makefile, "\r\n", "\n")
	m := versionLine.FindAllStringSubmatch(makefile, -1)
	if len(m) == 0 {
		return "", errors.New("the Makefile has no VERSION ?= line")
	}
	if len(m) > 1 || len(versionAssignment.FindAllString(makefile, -1)) > 1 {
		return "", errors.New("the Makefile has two VERSION lines or more: keep only the VERSION ?= line")
	}
	return m[0][1], nil
}

// checkVersion accepts a SemVer version without a leading v or build
// metadata, and says whether it is a prerelease (0.3.0-rc.1).
func checkVersion(v string) (prerelease bool, err error) {
	if strings.HasPrefix(v, "v") {
		return false, fmt.Errorf("the version %q starts with a v: write it without the v", v)
	}
	if strings.Contains(v, "+") {
		return false, fmt.Errorf("the version %q has build metadata (+…): a release version has none", v)
	}
	m := semver.FindStringSubmatch(v)
	if m == nil {
		return false, fmt.Errorf("the version %q is not a SemVer version (MAJOR.MINOR.PATCH, or MAJOR.MINOR.PATCH-PRERELEASE)", v)
	}
	return m[4] != "", nil
}

// changelogSection returns the body of CHANGELOG.md's "## <version>"
// section: from the line exactly equal to it to the next "## " line or the
// end, trimmed.
func changelogSection(changelog, version string) (string, error) {
	header := "## " + version
	lines := strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if line != header {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(lines[j], "## ") {
				end = j
				break
			}
		}
		body := strings.TrimSpace(strings.Join(lines[i+1:end], "\n"))
		if body == "" {
			return "", fmt.Errorf("CHANGELOG.md: the %q section is empty", header)
		}
		return body, nil
	}
	return "", fmt.Errorf("CHANGELOG.md has no %q section", header)
}

// newestSection returns the name of CHANGELOG.md's first "## " section, the
// newest, skipping "## Unreleased", the heading changes are written under
// until a release commit renames it; "" when there is none. Its "## " line is
// the header changelogSection looks for.
func newestSection(changelog string) string {
	for _, line := range strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok && name != "Unreleased" {
			return name
		}
	}
	return ""
}

// releaseNotes is what the release of version says: its section, with links
// into the repository repo, OWNER/NAME, at its tag.
func releaseNotes(changelog, version, repo string) (string, error) {
	section, err := changelogSection(changelog, version)
	if err != nil {
		return "", err
	}
	return absoluteLinks(section, "https://github.com/"+repo+"/blob/v"+version+"/"), nil
}

// absoluteLinks makes the relative links of CHANGELOG.md's markdown absolute
// under base (https://github.com/OWNER/NAME/blob/vVERSION/), so they work on
// the release page: docs/a.md becomes base+"docs/a.md" and #anchor
// base+"CHANGELOG.md#anchor". Links with a scheme or a leading / stay, and so
// does everything inside code spans and fenced code.
func absoluteLinks(md, base string) string {
	var b strings.Builder
	for md != "" {
		i := strings.IndexByte(md, '`')
		if i < 0 {
			b.WriteString(rewriteLinks(md, base))
			break
		}
		b.WriteString(rewriteLinks(md[:i], base))
		md = md[i:]
		n := len(md) - len(strings.TrimLeft(md, "`"))
		end := closingRun(md[n:], n)
		if end < 0 { // no closing run of the same length: the backticks are text
			b.WriteString(md[:n])
			md = md[n:]
			continue
		}
		b.WriteString(md[:n+end+n])
		md = md[n+end+n:]
	}
	return b.String()
}

// closingRun returns where in s a run of exactly n backticks starts, the
// end of a code span (or fence) opened by n backticks, or -1.
func closingRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == n {
			return i
		}
		i = j
	}
	return -1
}

func rewriteLinks(text, base string) string {
	for _, re := range []*regexp.Regexp{inlineLink, referenceLink} {
		var b strings.Builder
		last := 0
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			b.WriteString(text[last:m[2]])
			b.WriteString(absoluteTarget(text[m[2]:m[3]], base))
			last = m[3]
		}
		b.WriteString(text[last:])
		text = b.String()
	}
	return text
}

func absoluteTarget(target, base string) string {
	switch {
	case hasScheme.MatchString(target), strings.HasPrefix(target, "/"):
		return target
	case strings.HasPrefix(target, "#"):
		return base + "CHANGELOG.md" + target
	}
	return base + strings.TrimPrefix(target, "./")
}

// repoFromRemote returns OWNER/NAME from a GitHub remote URL (https, ssh or
// scp-like git@github.com:OWNER/NAME.git), and false for any other URL.
func repoFromRemote(url string) (string, bool) {
	m := githubRemote.FindStringSubmatch(url)
	if m == nil {
		return "", false
	}
	return m[1] + "/" + m[2], true
}
