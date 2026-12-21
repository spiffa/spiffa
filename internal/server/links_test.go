package server

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
)

// GET /api/link answers both links to a page, for the owner and for an
// agent on the local machine, and whether remote access is up; an unknown
// page is refused as the other routes refuse it.
func TestLinkRoute(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	s.publishImage("char-06")
	s.publishImage("char-05")
	th := s.newThread("char-06", map[string]any{"version": 1, "body": "the hat"})
	here, away := "http://"+s.cfg.HostPort(), "https://"+tunnelHost
	for who, as := range map[string]*testServer{"the owner": s, "an agent": s.agent("claude-code")} {
		for query, path := range map[string]string{
			"":                                   "/projects",
			"?asset=char-06":                     "/p/-/a/char-06",
			"?asset=char-06&version=2":           "/p/-/a/char-06/v/2",
			"?asset=char-06&thread=" + th.ID[:6]: "/p/-/a/char-06/v/1#t-" + th.ID[:8],
			"?thread=" + th.ID:                   "/p/-/a/char-06/v/1#t-" + th.ID[:8],
			"?asset=char-06&version=2&thread=" + th.ID: "/p/-/a/char-06/v/2#t-" + th.ID[:8],
		} {
			var got api.LinkAnswer
			as.json(http.MethodGet, "/api/link"+query, nil, http.StatusOK, &got)
			if want := (api.LinkAnswer{Links: api.Links{Local: here + path, Remote: away + path}, State: "up"}); got != want {
				t.Errorf("GET /api/link%s by %s = %+v, want %+v", query, who, got, want)
			}
		}
	}
	for query, c := range map[string]struct {
		status int
		msg    string
	}{
		"?asset=char-07":                     {http.StatusNotFound, "no asset char-07"},
		"?asset=char-06&version=3":           {http.StatusNotFound, "no v3 of char-06"},
		"?asset=char-06&version=0":           {http.StatusBadRequest, "version must be a whole number of at least 1"},
		"?asset=char-06&thread=abcdef12":     {http.StatusNotFound, "no thread abcdef12"},
		"?asset=char-06&thread=" + th.ID[:3]: {http.StatusBadRequest, `id "` + th.ID[:3] + `" is too short: give at least 4 characters`},
		"?asset=char-05&thread=" + th.ID:     {http.StatusBadRequest, "thread " + th.ID[:8] + " is on char-06, not char-05"},
		"?version=1":                         {http.StatusBadRequest, "version 1: give its asset too"},
	} {
		if got := s.errorOf(http.MethodGet, "/api/link"+query, nil, c.status); got != c.msg {
			t.Errorf("GET /api/link%s: %q, want %q", query, got, c.msg)
		}
	}

	down := newTestServer(t)
	down.cloudflared.setHost("")
	var got api.LinkAnswer
	down.json(http.MethodGet, "/api/link", nil, http.StatusOK, &got)
	if want := (api.LinkAnswer{Links: api.Links{Local: here + "/projects"}, State: "down", Why: "the quick tunnel is not running or restarting"}); got != want {
		t.Errorf("GET /api/link with cloudflared down = %+v, want %+v", got, want)
	}
}

// Remotely GET /api/link answers a paired device only, with the
// links and that remote access is up, and nothing else.
func TestLinkRouteRemotely(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired := s.device("203.0.113.7")
	if msg := paired.errorOf(http.MethodGet, "/api/link?asset=char-06", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device: %q", msg)
	}
	paired.pair("Paired")
	res, body := paired.do(http.MethodGet, "/api/link?asset=char-06", nil)
	want := `{"local":"http://` + s.cfg.HostPort() + `/p/-/a/char-06","remote":"https://` + tunnelHost + `/p/-/a/char-06","state":"up"}`
	if res.StatusCode != http.StatusOK || !jsonEqual(t, string(body), want) {
		t.Errorf("a paired device: %d %s, want %s", res.StatusCode, body, want)
	}
}

// Every link answer reads the tunnel's address again first, at most once
// in 5 seconds, and gives the remote link only while the latest read found
// the tunnel: a tunnel that restarted at a new address with no failed read
// in between is given at its new one by the first answer after the 5
// seconds; while cloudflared is down or restarting there is none, though
// the Host check keeps the last address.
func TestLinkRouteReadsTheAddressAgain(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	link := func(when, wantRemote, wantState string) {
		t.Helper()
		var got api.LinkAnswer
		s.json(http.MethodGet, "/api/link?asset=char-06", nil, http.StatusOK, &got)
		if got.Remote != wantRemote || got.State != wantState {
			t.Errorf("%s: remote %q, state %s; want %q, %s", when, got.Remote, got.State, wantRemote, wantState)
		}
	}
	link("the first answer", "https://"+tunnelHost+"/p/-/a/char-06", "up")
	reads := s.cloudflared.reads.Load()
	const moved = "moved-spiffa.trycloudflare.com"
	s.cloudflared.setHost(moved)
	link("within 5 seconds", "https://"+tunnelHost+"/p/-/a/char-06", "up")
	if n := s.cloudflared.reads.Load() - reads; n != 0 {
		t.Errorf("an answer within 5 seconds of the last read read the address %d times", n)
	}
	s.watcher().SetRefreshGap(0) // the 5 seconds have passed
	link("after the 5 seconds", "https://"+moved+"/p/-/a/char-06", "up")
	s.cloudflared.setHost("")
	link("cloudflared down", "", "down")
	if got := s.watcher().Known(); got != moved {
		t.Errorf("the Host check's address after a failed read: %q, want %q", got, moved)
	}
}

// callTool calls an MCP tool without arguments, as the agent s is, and
// returns the text it answers.
func (s *testServer) callTool(name string) string {
	s.t.Helper()
	req := s.request(http.MethodPost, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": map[string]any{}}})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, body := s.send(req)
	// the answer is the one event of a stream
	_, data, ok := strings.Cut("\n"+string(body), "\ndata: ")
	var answer struct {
		Result struct {
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal([]byte(strings.SplitN(data, "\n", 2)[0]), &answer); !ok || err != nil || len(answer.Result.Content) != 1 {
		s.t.Fatalf("calling %s: %d %s (%v)", name, res.StatusCode, body, err)
	}
	return answer.Result.Content[0].Text
}

// Links, pairing and MCP follow remote access: they give its address while
// it is up, and while it is off or down, in any mode, none, with the
// reason. A pairing code is made only for an address that answers.
func TestLinksAndPairingFollowTheMode(t *testing.T) {
	const off = "remote access is off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)"
	held := RemoteListener{Err: errors.New("bind: address already in use")}
	dead := func(t *testing.T) *testServer {
		s := newTestServer(t)
		s.cloudflared.setHost("")
		return s
	}
	for name, c := range map[string]struct {
		server     func(t *testing.T) *testServer
		state, why string
	}{
		"off":                            {func(t *testing.T) *testServer { return newRemoteServer(t, config.Remote{Mode: config.RemoteOff}) }, "off", off},
		"quick tunnel, cloudflared down": {dead, "down", "the quick tunnel is not running or restarting"},
		"quick tunnel up":                {newTestServer, "up", ""},
		// the address is known, and nothing answers there
		"quick tunnel up, listener down": {func(t *testing.T) *testServer {
			s := newTestServer(t)
			s.serveOn(held)
			eventually(t, "the listener's reason", func() bool { return s.srv.access().down.Load() != nil })
			return s
		}, "down", "the remote listener could not take 127.0.0.1:7730: bind: address already in use"},
		"url up": {func(t *testing.T) *testServer { return newRemoteServer(t, remoteModes["url"]) }, "up", ""},
		"url, listener down": {func(t *testing.T) *testServer {
			s := newRemoteServer(t, remoteModes["url"])
			s.serveOn(held)
			eventually(t, "the listener's reason", func() bool { return s.srv.access().down.Load() != nil })
			return s
		}, "down", "the remote listener could not take 127.0.0.1:7730: bind: address already in use"},
		"direct up": {func(t *testing.T) *testServer { s, _, _ := newDirectServer(t); return s }, "up", ""},
		"direct, no certificate": {func(t *testing.T) *testServer {
			ln := loopback(t)
			s := newRemoteServer(t, direct(ln.Addr().String(), "/nope/cert.pem", "/nope/key.pem"))
			s.serveOn(RemoteListener{Listener: ln})
			eventually(t, "the listener's reason", func() bool { return s.srv.access().down.Load() != nil })
			return s
		}, "down", "the remote listener has no certificate: reading SPIFFA_REMOTE_CERT /nope/cert.pem: "},
	} {
		t.Run(name, func(t *testing.T) {
			s := c.server(t)
			origin := ""
			if c.state == "up" {
				origin = s.device("").origin()
			}
			// the reason an unreadable file gives ends as the system says it
			same := func(got string) bool {
				if strings.HasSuffix(c.why, ": ") {
					return strings.HasPrefix(got, c.why)
				}
				return got == c.why
			}
			var l api.LinkAnswer
			s.json(http.MethodGet, "/api/link", nil, http.StatusOK, &l)
			local := s.cfg.URL() + "/projects"
			remote := ""
			if origin != "" {
				remote = origin + "/projects"
			}
			if l.Local != local || l.Remote != remote || l.State != c.state || !same(l.Why) {
				t.Errorf("GET /api/link = %+v, want %s, %q, %s and %q", l, local, remote, c.state, c.why)
			}

			words := s.agent("claude-code").callTool("get_link")
			first, second, _ := strings.Cut(words, "\nRemote: ")
			if want := remote + " (paired devices only)"; first != "Local: "+local || c.state == "up" && second != want || c.state != "up" && !same(second) {
				t.Errorf("get_link = %q", words)
			}

			res, body := s.do(http.MethodPost, "/api/pairing", nil)
			var codes int
			if err := s.st.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM pairing_codes").Scan(&codes); err != nil {
				t.Fatal(err)
			}
			if c.state != "up" {
				var e api.Error
				if err := json.Unmarshal(body, &e); err != nil || res.StatusCode != http.StatusConflict || !same(e.Error) || codes != 0 {
					t.Errorf("POST /api/pairing = %d %s, %d codes made; want a 409 with %q and none", res.StatusCode, body, codes, c.why)
				}
				return
			}
			var p api.Pairing
			answer(t, "POST /api/pairing", res, body, http.StatusCreated, &p)
			if u, err := url.Parse(p.URL); err != nil || u.Scheme+"://"+u.Host != origin || u.Path != "/pair" || u.Fragment == "" || codes != 1 {
				t.Errorf("the pairing link %s, %d codes made; want one at %s/pair#", p.URL, codes, origin)
			}
		})
	}
}

// Local health tells how remote access is, for spiffa status and Devices:
// its mode and address, whether its listener is up or why not, and direct
// mode's certificate. Remote health tells a paired device its mode alone.
func TestHealthTellsTheRemoteState(t *testing.T) {
	health := func(s *testServer) api.RemoteStatus {
		t.Helper()
		var h api.Health
		s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
		return h.Remote
	}
	s, client, origin := newDirectServer(t)
	eventually(t, "the remote listener", s.srv.access().listening.Load)
	cert := s.srv.access().certs.Load().Status()
	addr := s.cfg.Remote.Listen
	got := health(s)
	if got.Certificate == nil || *got.Certificate != cert || !cert.SelfSigned {
		t.Errorf("the certificate %+v, want the self-signed %+v", got.Certificate, cert)
	}
	got.Certificate = nil
	if want := (api.RemoteStatus{Mode: "direct", Stable: true, Host: addr, Listen: addr, Listening: true}); got != want {
		t.Errorf("direct: %+v, want %+v", got, want)
	}

	// a paired device learns the mode, and nothing of the local machine
	req := newRequest(t, http.MethodGet, origin+"/api/health", nil)
	req.AddCookie(s.pairOver(client, origin))
	_, body := sendWith(t, client, req)
	var all, remote map[string]any
	if err := json.Unmarshal(body, &all); err != nil {
		t.Fatal(err)
	}
	remote, _ = all["remote"].(map[string]any)
	if keys := slices.Sorted(maps.Keys(all)); !slices.Equal(keys, []string{"ok", "remote", "uploadMax", "version"}) {
		t.Errorf("remote health has %v", keys)
	}
	if want := map[string]any{"mode": "direct", "stable": true}; !maps.Equal(remote, want) {
		t.Errorf("remote health's remote is %v, want %v", remote, want)
	}

	open := remoteModes["url"]
	open.Listen = "0.0.0.0:7730"
	if got := health(newRemoteServer(t, open)); !got.Public || got.Mode != "url" || got.Host != "spiffa.example.test" || got.Certificate != nil || got.Why != "" {
		t.Errorf("on every address: %+v, want public", got)
	}
	if got, want := health(newRemoteServer(t, config.Remote{Mode: config.RemoteOff})), (api.RemoteStatus{Mode: "off",
		Why: "remote access is off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)"}); got != want {
		t.Errorf("off: %+v, want %+v", got, want)
	}

	down := newRemoteServer(t, remoteModes["url"])
	down.serveOn(RemoteListener{Err: errors.New("bind: address already in use")})
	eventually(t, "the listener's reason", func() bool { return down.srv.access().down.Load() != nil })
	if got := health(down); got.Listening || got.Why != "the remote listener could not take 127.0.0.1:7730: bind: address already in use" {
		t.Errorf("a listener that is down: %+v", got)
	}
}
