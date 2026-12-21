package install

import (
	"context"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spiffa/spiffa/internal/config"
)

// The rules the Spiffa app's filter holds spiffa:// links to (its links.rs),
// which AppLink mirrors: a project's handle of at most maxAppHandle
// characters, runs of lowercase letters and digits joined by single '-',
// or "-" for no project; a slug of at most maxAppSlug characters, each
// segment of it a lowercase letter or digit followed by those, '.', '_' or
// '-'; a version of digits; and a thread fragment of 4 to 32 hex digits.
var (
	appHandle      = regexp.MustCompile(`^(-|[a-z0-9]+(-[a-z0-9]+)*)$`)
	appSlugSegment = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	appVersion     = regexp.MustCompile(`^[0-9]+$`)
	appFragment    = regexp.MustCompile(`^t-[0-9a-f]{4,32}$`)
)

const (
	maxAppSlug   = 120
	maxAppHandle = 40
)

// appScheme is the key the Spiffa app's installer registers its spiffa:
// scheme under.
const (
	appScheme = `HKCU\` + appKey
	appKey    = `Software\Classes\spiffa`
)

// macOpen is macOS' program that opens links, which a test replaces.
var macOpen = "/usr/bin/open"

// AppLink is the spiffa:// link the Spiffa app opens localURL by, when localURL
// is the page of an asset on the server at base (such as
// http://127.0.0.1:7531/): <base>p/<handle>/a/<slug>[/v/<n>][#t-<hex>],
// the address the server gives it (/p/-/a/… for an asset in no project),
// becomes spiffa://p/<handle>/a/…, and the old <base>a/<slug>… becomes
// spiffa://a/…; with no query and no user, as the app's filter takes it.
// Any other address, such as a comparison's (which has ?from=) or
// /devices, is not ok.
func AppLink(localURL, base string) (link string, ok bool) {
	page, fragment, hasFragment := strings.Cut(localURL, "#")
	if hasFragment && !appFragment.MatchString(fragment) {
		return "", false
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(page)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Scheme != b.Scheme || u.Host != b.Host {
		return "", false
	}
	// as the app's URL parser does, without the dot segments
	path := b.ResolveReference(u).EscapedPath()
	prefix := "a/"
	if inProject, ok := strings.CutPrefix(path, b.Path+"p/"); ok {
		handle, _, _ := strings.Cut(inProject, "/")
		if len(handle) > maxAppHandle || !appHandle.MatchString(handle) {
			return "", false
		}
		prefix = "p/" + handle + "/a/"
	}
	rest, ok := strings.CutPrefix(path, b.Path+prefix)
	if !ok {
		return "", false
	}
	slug, version, hasVersion := strings.Cut(rest, "/v/")
	if hasVersion && !appVersion.MatchString(version) || len(slug) > maxAppSlug {
		return "", false
	}
	for segment := range strings.SplitSeq(slug, "/") {
		if !appSlugSegment.MatchString(segment) {
			return "", false
		}
	}
	link = "spiffa://" + prefix + rest
	if hasFragment {
		link += "#" + fragment
	}
	return link, true
}

// OpenInApp has the Spiffa app open link, a spiffa:// link, where it is
// installed: on macOS, and on the Windows that spiffa runs on or that WSL is
// in, whose registry has the spiffa scheme then, and goes to env's Spiffa
// (appOpens): the link names none, as any web page may open one. It tells
// whether the app was asked to; on any other system, or without the app, the
// link is not opened.
func OpenInApp(ctx context.Context, env Env, link string) (opened bool, err error) {
	in := &installer{ctx: ctx, env: env}
	switch {
	case env.OS == "darwin":
		if !appOpens(ctx, env) {
			return false, nil
		}
		// it fails where macOS knows no app of this identifier
		_, err := in.run(macOpen, "-b", config.AppID, link)
		return err == nil, nil
	case appRegistered != nil:
		if !appRegistered() {
			return false, nil
		}
	case env.Distro == "":
		return false, nil
	default:
		if _, err := in.run(filepath.Join(env.System32, "reg.exe"), "query", appScheme); err != nil {
			return false, nil
		}
	}
	if !appOpens(ctx, env) {
		return false, nil
	}
	if _, err := in.run(filepath.Join(env.System32, "rundll32.exe"), "url.dll,FileProtocolHandler", link); err != nil {
		return false, err
	}
	return true, nil
}
