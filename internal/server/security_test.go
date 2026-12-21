package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestRefusesAnotherHost(t *testing.T) {
	s := newTestServer(t)
	for host, want := range map[string]int{
		"127.0.0.1:7720":    http.StatusOK,
		"localhost:7720":    http.StatusOK,
		"evil.example":      http.StatusForbidden,
		"evil.example:7720": http.StatusForbidden,
		"127.0.0.1:7531":    http.StatusForbidden,
	} {
		req, _ := http.NewRequest(http.MethodGet, s.ts.URL+"/api/health", nil)
		req.Host = host
		if res, body := s.send(req); res.StatusCode != want {
			t.Errorf("Host %s: %d %s, want %d", host, res.StatusCode, body, want)
		}
	}
}

// A front door pointed at the local listener would hand whoever comes
// through it the owner's rights, as many send the upstream's own address for
// the Host. The headers they add tell of them: each alone is refused, on
// every route, with the address to point it to instead.
func TestTheLocalListenerRefusesAFrontDoor(t *testing.T) {
	const here = "this is Spiffa's local address, which is for this machine alone: "
	for mode, want := range map[string]string{
		"quick-tunnel": "point the front door to the remote listener, 127.0.0.1:7730 (SPIFFA_REMOTE_LISTEN)",
		"url":          "point the front door to the remote listener, 127.0.0.1:7730 (SPIFFA_REMOTE_LISTEN)",
		"direct":       "in direct mode devices open https://192.0.2.20:7533 themselves",
		"off":          "remote access is off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)",
	} {
		r, ok := remoteModes[mode]
		if !ok {
			r = config.Remote{Mode: config.RemoteOff}
		}
		s := newRemoteServer(t, r)
		agent := s.agent("claude-code")
		for name, value := range map[string]string{"Forwarded": "for=203.0.113.7", "X-Forwarded-For": "203.0.113.7", "X-Forwarded-Host": "spiffa.example.test",
			"X-Real-Ip": "203.0.113.7", "Cf-Connecting-Ip": "203.0.113.7"} {
			for _, c := range []struct {
				as           *testServer
				method, path string
			}{
				{s, http.MethodGet, "/"}, {s, http.MethodGet, "/api/health"}, {s, http.MethodGet, "/api/assets"}, {s, http.MethodPost, "/api/pairing"},
				{s, http.MethodGet, "/dist/app.js"}, {agent, http.MethodPost, "/mcp"}, {agent, http.MethodGet, "/api/wait?timeout=1"}, {s, http.MethodPost, "/api/uploads"},
			} {
				req := c.as.request(c.method, c.path, nil)
				req.Header.Set(name, value)
				res, body := s.send(req)
				var e api.Error
				if err := json.Unmarshal(body, &e); err != nil || res.StatusCode != http.StatusForbidden || e.Error != here+want {
					t.Errorf("%s mode, %s %s with %s: %d %s, want a 403 %q", mode, c.method, c.path, name, res.StatusCode, body, here+want)
				}
			}
		}
		var codes int
		if err := s.st.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM pairing_codes").Scan(&codes); err != nil || codes != 0 {
			t.Errorf("%s mode: a refused request made %d pairing codes (%v)", mode, codes, err)
		}
		s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
	}
}

func TestWritesNeedTheSpiffaHeader(t *testing.T) {
	s := newTestServer(t)
	for _, method := range []string{http.MethodPost, http.MethodOptions, http.MethodPatch, http.MethodDelete, http.MethodPut} {
		req, _ := http.NewRequest(method, s.ts.URL+"/api/shutdown", strings.NewReader("{}"))
		req.Host = s.cfg.HostPort()
		res, body := s.send(req)
		if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "missing X-Spiffa header") {
			t.Errorf("%s without X-Spiffa: %d %s", method, res.StatusCode, body)
		}
	}
	// a browser says where a request comes from; another site's is refused
	req, _ := http.NewRequest(http.MethodPost, s.ts.URL+"/api/shutdown", nil)
	req.Host = s.cfg.HostPort()
	req.Header.Set("X-Spiffa", "1")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, body := s.send(req); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "cross-origin") {
		t.Errorf("a cross-site write: %d %s", res.StatusCode, body)
	}
	// still running
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
}

// A page of another site reads nothing of the API either, on both listeners
// and before anything the request names is looked at, such as a project's
// folder: not by a fetch, a picture or a link, nor by a socket, which some
// browsers send without saying where it comes from but for its Origin.
// Another port of this machine is another site's as well. Spiffa's own page,
// a socket of it whatever a browser calls it, an address typed in or opened
// from another program, and a program that is no browser read as they did; and
// any site may link to a page. So it is in each mode of remote access, and
// however a front door writes the Host it passes on.
func TestAPageOfAnotherSiteReadsNothing(t *testing.T) {
	local := newTestServer(t)
	byURL, direct := newRemoteServer(t, remoteModes["url"]), newRemoteServer(t, remoteModes["direct"])
	// at reads with a device paired at the server's address, sent on for host
	at := func(s *testServer, host string) func(path string) *http.Request {
		d := s.pairedAt(s.cfg.Remote.Host, "Paired")
		d.host = host
		return func(path string) *http.Request { return d.request(http.MethodGet, path, nil) }
	}
	const refused = "cross-origin request refused"
	for _, on := range []struct {
		name, own, sameSite string
		request             func(path string) *http.Request
	}{
		{"the local listener", "http://127.0.0.1:7720", "http://127.0.0.1:3000", func(path string) *http.Request { return local.request(http.MethodGet, path, nil) }},
		{"the remote listener", "https://spiffa.example.test", "https://evil.example.test", at(byURL, "spiffa.example.test")},
		{"the remote listener, behind a front door that writes the Host in its way", "https://spiffa.example.test", "https://spiffa.example.test:8443", at(byURL, "Spiffa.Example.Test:443")},
		{"the remote listener of direct mode", "https://192.0.2.20:7533", "https://192.0.2.20:3000", at(direct, "192.0.2.20:7533")},
	} {
		for _, c := range []struct {
			who     string
			headers map[string]string
			refused bool
		}{
			{"a program", nil, false},
			{"Spiffa's page", map[string]string{"Sec-Fetch-Site": "same-origin"}, false},
			{"a module of Spiffa's page", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": on.own}, false},
			{"an address typed in", map[string]string{"Sec-Fetch-Site": "none"}, false},
			{"a socket of Spiffa's page", map[string]string{"Origin": on.own}, false},
			{"a socket of Spiffa's page that a browser calls another site's", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": on.own}, false},
			{"another site", map[string]string{"Sec-Fetch-Site": "cross-site"}, true},
			{"another site's script", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, true},
			{"a page on another port or subdomain", map[string]string{"Sec-Fetch-Site": "same-site"}, true},
			{"its script", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": on.sameSite}, true},
			{"its socket, with no word of the site", map[string]string{"Origin": on.sameSite}, true},
			{"a page of no origin", map[string]string{"Origin": "null"}, true},
			{"a word no browser sends", map[string]string{"Sec-Fetch-Site": "elsewhere"}, true},
		} {
			for _, path := range []string{"/api/assets", "/api/health", "/api/wait?timeout=1", "/api/ws?project=" + url.QueryEscape(testenv.Abs("/nowhere")),
				"/api/assets?project=" + url.QueryEscape(testenv.Abs("/nowhere")), "/api/blobs/" + strings.Repeat("0", 64)} {
				req := on.request(path)
				for name, value := range c.headers {
					req.Header.Set(name, value)
				}
				if on.name != "the local listener" && strings.HasPrefix(path, "/api/ws") && c.headers["Origin"] == "" {
					continue // a socket from there always needs its Origin
				}
				res, body := local.send(req)
				if got := res.StatusCode == http.StatusForbidden && strings.Contains(string(body), refused); got != c.refused {
					t.Errorf("%s, GET %s from %s: %d %.80s; want it refused %t", on.name, path, c.who, res.StatusCode, body, c.refused)
				}
			}
			// a link to a page, as in a chat or an e-mail
			req := on.request("/")
			for name, value := range c.headers {
				req.Header.Set(name, value)
			}
			if res, body := local.send(req); res.StatusCode != http.StatusOK {
				t.Errorf("%s, a page opened from %s: %d %.80s", on.name, c.who, res.StatusCode, body)
			}
		}
	}
}

func TestEveryAnswerForbidsFraming(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"/", "/a/char-06/head", "/api/health", "/api/assets/nope", "/nope", "/dist/app.js", "/sw.js", "/manifest.webmanifest"} {
		res, _ := s.do(http.MethodGet, path, nil)
		h := res.Header
		if h.Get("X-Frame-Options") != "DENY" || h.Get("Content-Security-Policy") != "frame-ancestors 'none'" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: headers %v", path, h)
		}
	}
	res, _ := s.do(http.MethodPost, "/api/assets", "{")
	if res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("an error answer lacks X-Frame-Options")
	}
}

func TestBodySizeIsLimited(t *testing.T) {
	s := newTestServer(t)
	big := `{"body":"` + strings.Repeat("x", 2<<20) + `"}`
	if msg := s.errorOf(http.MethodPost, "/api/assets", big, http.StatusRequestEntityTooLarge); msg != "body too large" {
		t.Errorf("error = %q", msg)
	}
	for _, body := range []string{"[1]", `{"slug":"x"} garbage`, `{"slug":"x"}{"x":1}`, "{"} {
		if msg := s.errorOf(http.MethodPost, "/api/assets", body, http.StatusBadRequest); msg != "body is not a JSON object" {
			t.Errorf("%s: %q", body, msg)
		}
	}
	if msg := s.errorOf(http.MethodPost, "/api/assets", `{"slug":"x","text":"y"}`, http.StatusBadRequest); msg != `body has an unknown field "text"` {
		t.Errorf("an unknown field: %q", msg)
	}
	if msg := s.errorOf(http.MethodPost, "/api/assets", `{"slug":5}`, http.StatusBadRequest); msg != "body field slug is not a string" {
		t.Errorf("a field of the wrong type: %q", msg)
	}
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, nil)
}

func TestABodyOfAMegabyteIsTaken(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	text := strings.Repeat("ä", 600_000) // 1.2 MB of UTF-8
	s.newThread("char-06", map[string]any{"body": text})
	s.newThread("char-06", `{"body":"x"}  `+"\n")
}

func TestPagePathsAreStrict(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	s.publishImage("char-06/head")
	for path, want := range map[string]string{
		"/":                                  "text/html; charset=utf-8",
		"/projects":                          "text/html; charset=utf-8",
		"/a/char-06":                         "text/html; charset=utf-8",
		"/a/char-06/head/v/3":                "text/html; charset=utf-8",
		"/devices":                           "text/html; charset=utf-8",
		"/docs/remote-access":                "text/html; charset=utf-8",
		"/pair":                              "text/html; charset=utf-8",
		"/dist/app.js":                       "text/javascript; charset=utf-8",
		"/dist/app.css":                      "text/css; charset=utf-8",
		"/dist/Inter-Regular-6HYMGWZS.woff2": "font/woff2",
	} {
		res, _ := s.do(http.MethodGet, path, nil)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != want {
			t.Errorf("%s: %d %s, want 200 %s", path, res.StatusCode, res.Header.Get("Content-Type"), want)
		}
	}
	if got := s.errorOf(http.MethodGet, "/dist/notes.txt", nil, http.StatusNotFound); got != "not found" {
		t.Errorf("/dist/notes.txt: %q", got)
	}
	for _, path := range []string{"/dist/notes.txt", "/dist/missing.js", "/dist/index.html", "/dist/.gitkeep", "/dist/../index.html", "/dist/%2e%2e/index.html", "/dist/", "/a", "/a/", "/r/0123456789ab", "/index.html", "/web/index.html", "/api/nope"} {
		if res, body := s.do(http.MethodGet, path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d %s, want 404", path, res.StatusCode, body)
		}
	}
}
