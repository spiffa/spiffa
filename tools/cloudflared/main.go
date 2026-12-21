// Command cloudflared checks the cloudflared that Spiffa downloads, pinned
// in internal/cloudflared, against Cloudflare's release of it on GitHub, and
// tells when a newer release is out. Run it from the repository's root as
// go run ./tools/cloudflared, which make cloudflared-pin does. With
// -download it also downloads the pinned files, as Spiffa does, and so
// checks them against the pin.
//
// It exits 0 when the pin is right and 1 when it is not, when Cloudflare no
// longer supports that release, or when GitHub could not be asked. A newer
// release alone is told, and is no failure.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/cloudflared"
)

// api is GitHub's address for cloudflared's releases.
const api = "https://api.github.com/repos/cloudflare/cloudflared/releases"

func main() {
	download := flag.Bool("download", false, "also download the pinned files and check them")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := check(ctx, os.Stdout, api, time.Now())
	if *download {
		err = errors.Join(err, fetch(ctx, os.Stdout))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cloudflared-pin:", err)
		os.Exit(1)
	}
}

// release is what GitHub tells of one.
type release struct {
	Tag       string    `json:"tag_name"`
	Published time.Time `json:"published_at"`
	Notes     string    `json:"body"`
	Assets    []struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"` // sha256:<hex>
	} `json:"assets"`
}

// check compares the pin with its release at api, tells out about it, and
// returns what is wrong with it as of now.
func check(ctx context.Context, out io.Writer, api string, now time.Time) error {
	pinned, err := ask(ctx, api+"/tags/"+cloudflared.Version)
	if err != nil {
		return err
	}
	latest, err := ask(ctx, api+"/latest")
	if err != nil {
		return err
	}
	var wrong []error
	assets := cloudflared.Assets()
	for _, target := range slices.Sorted(maps.Keys(assets)) {
		if err := compare(pinned, assets[target]); err != nil {
			wrong = append(wrong, fmt.Errorf("%s: %w", target, err))
			continue
		}
		fmt.Fprintf(out, "%s: %s is as GitHub and the release notes say\n", target, assets[target].Name)
	}
	const day = "2006-01-02"
	end := pinned.Published.AddDate(1, 0, 0)
	if now.After(end) {
		wrong = append(wrong, fmt.Errorf("Cloudflare supported %s until %s", cloudflared.Version, end.Format(day)))
	} else {
		fmt.Fprintf(out, "Cloudflare supports %s until %s\n", cloudflared.Version, end.Format(day))
	}
	if latest.Tag == cloudflared.Version {
		fmt.Fprintln(out, "it is the latest release")
	} else {
		fmt.Fprintf(out, "the latest release is %s, of %s: internal/cloudflared/pin.go says how to move the pin\n",
			latest.Tag, latest.Published.Format(day))
	}
	return errors.Join(wrong...)
}

// ask gets the release at address.
func ask(ctx context.Context, address string) (r release, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return r, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("%s answered %s", address, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&r); err != nil {
		return r, fmt.Errorf("reading %s: %w", address, err)
	}
	return r, nil
}

// compare tells how r's file of want's name differs from want.
func compare(r release, want cloudflared.Asset) error {
	var wrong []error
	found := false
	for _, a := range r.Assets {
		if a.Name != want.Name {
			continue
		}
		found = true
		if a.Size != want.Size {
			wrong = append(wrong, fmt.Errorf("%s is %d bytes, the pin says %d", a.Name, a.Size, want.Size))
		}
		if a.Digest != "sha256:"+want.SHA256 {
			wrong = append(wrong, fmt.Errorf("GitHub's digest of %s is %s, the pin says %s", a.Name, a.Digest, want.SHA256))
		}
	}
	if !found {
		return fmt.Errorf("the release %s has no %s", r.Tag, want.Name)
	}
	// the notes hash the program itself, also where it is in an archive
	program := want.File
	if want.Program != nil {
		program = *want.Program
	}
	noted := "nothing"
	for line := range strings.Lines(r.Notes) {
		if name, sum, ok := strings.Cut(strings.TrimSpace(line), ": "); ok && name == want.Name {
			noted = sum
		}
	}
	if noted != program.SHA256 {
		wrong = append(wrong, fmt.Errorf("the release notes say %s for %s, the pin says %s", noted, want.Name, program.SHA256))
	}
	return errors.Join(wrong...)
}

// fetch downloads every pinned file as Spiffa does, which checks its size
// and SHA-256, and those of the program in an archive, and keeps none.
func fetch(ctx context.Context, out io.Writer) error {
	dir, err := os.MkdirTemp("", "cloudflared-pin-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var wrong []error
	for _, target := range slices.Sorted(maps.Keys(cloudflared.Assets())) {
		started := time.Now()
		path, err := cloudflared.GetFor(ctx, target, dir, nil)
		if err == nil {
			fmt.Fprintf(out, "%s: downloaded and right, in %.1f s\n", target, time.Since(started).Seconds())
			err = os.Remove(path)
		}
		if err != nil {
			wrong = append(wrong, fmt.Errorf("%s: %w", target, err))
		}
	}
	return errors.Join(wrong...)
}
