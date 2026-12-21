package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/cloudflared"
)

var published = time.Date(2026, 12, 17, 17, 26, 42, 0, time.UTC)

// asPinned is the pinned release as GitHub tells of it when the pin is right.
func asPinned() map[string]any {
	notes := "### SHA256 Checksums:\n```\ncloudflared-linux-386: 00\n"
	var files []map[string]any
	for _, a := range cloudflared.Assets() {
		program := a.File
		if a.Program != nil {
			program = *a.Program
		}
		notes += a.Name + ": " + program.SHA256 + "\n"
		files = append(files, map[string]any{"name": a.Name, "size": a.Size, "digest": "sha256:" + a.SHA256})
	}
	return map[string]any{"tag_name": cloudflared.Version, "published_at": published, "body": notes + "```\n", "assets": files}
}

// The pin is right when GitHub's sizes and digests and the release notes'
// hashes are its own; a newer release is told of, and a pin Cloudflare no
// longer supports is wrong.
func TestCheck(t *testing.T) {
	linux, mac := cloudflared.Assets()["linux/amd64"], cloudflared.Assets()["darwin/arm64"]
	file := func(r map[string]any, name string) map[string]any {
		for _, f := range r["assets"].([]map[string]any) {
			if f["name"] == name {
				return f
			}
		}
		t.Fatalf("no %s", name)
		return nil
	}
	for name, test := range map[string]struct {
		change       func(pinned, latest map[string]any)
		later        time.Duration
		says, errors string // a part of the output, of the error; "" is none
	}{
		"right": {says: "it is the latest release"},
		"a newer release": {
			change: func(_, latest map[string]any) { latest["tag_name"] = "2027.1.1" },
			says:   "the latest release is 2027.1.1, of 2026-12-17",
		},
		"another digest": {
			change: func(pinned, _ map[string]any) { file(pinned, linux.Name)["digest"] = "sha256:00" },
			errors: "linux/amd64: GitHub's digest of " + linux.Name + " is sha256:00",
		},
		"another size": {
			change: func(pinned, _ map[string]any) { file(pinned, linux.Name)["size"] = 5 },
			errors: linux.Name + " is 5 bytes",
		},
		"another program in the archive": {
			change: func(pinned, _ map[string]any) {
				pinned["body"] = strings.Replace(pinned["body"].(string), mac.Program.SHA256, mac.SHA256, 1)
			},
			errors: "darwin/arm64: the release notes say " + mac.SHA256,
		},
		"a file gone": {
			change: func(pinned, _ map[string]any) { file(pinned, mac.Name)["name"] = "other" },
			errors: "darwin/arm64: the release " + cloudflared.Version + " has no " + mac.Name,
		},
		"a year old":                   {later: 364 * 24 * time.Hour, says: "until 2027-12-17"},
		"older than Cloudflare's year": {later: 366 * 24 * time.Hour, errors: "supported " + cloudflared.Version + " until 2027-12-17"},
		"no such release": {
			change: func(pinned, _ map[string]any) { clear(pinned) },
			errors: "answered 404 Not Found",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pinned, latest := asPinned(), asPinned()
			if test.change != nil {
				test.change(pinned, latest)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				answer := map[string]map[string]any{"/tags/" + cloudflared.Version: pinned, "/latest": latest}[r.URL.Path]
				if len(answer) == 0 {
					http.NotFound(w, r)
					return
				}
				if err := json.NewEncoder(w).Encode(answer); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			var out strings.Builder
			err := check(t.Context(), &out, srv.URL, published.Add(test.later))
			if test.errors == "" && err != nil || test.errors != "" && (err == nil || !strings.Contains(err.Error(), test.errors)) {
				t.Errorf("the error is %v, want %q", err, test.errors)
			}
			if !strings.Contains(out.String(), test.says) {
				t.Errorf("it says %q, want %q", out.String(), test.says)
			}
		})
	}
}
