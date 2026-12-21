// Command putprofiles writes unclaimed render profiles into a Spiffa home,
// for the page's smoke tests (harness.mjs addProfile): the profiles Spiffa
// had before projects gave profiles, which every project sees. Nothing
// else makes one now, and a smoke's assets in no project see no project's
// profiles. The server may be running on the home.
//
//	go run ./internal/store/storetest/putprofiles -home DIR -spec FILE
//
// The spec is spiffa.json's profiles field, {"profiles": {id: profile}},
// read and checked as spiffa.json is (projectfile.Parse); each path is
// absolute. They are written as the allow of a project's settings writes
// a project's (service.ApplyProfiles), with no project: an id written
// before is written again. No build is queued or recorded: a smoke records
// a prebuilt module's build with spiffa profile record.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/projectfile"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

func main() {
	home := flag.String("home", "", "the Spiffa home of a test server (SPIFFA_HOME)")
	specPath := flag.String("spec", "", "the spec, a JSON file")
	flag.Parse()
	if *home == "" || *specPath == "" || flag.NArg() > 0 {
		log.Fatal("usage: putprofiles -home DIR -spec FILE")
	}
	if err := put(context.Background(), *home, *specPath); err != nil {
		log.Fatal(err)
	}
}

// put writes the profiles of the spec at specPath into home, unclaimed.
func put(ctx context.Context, home, specPath string) error {
	if err := livetest.Refuse(home); err != nil {
		return err
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		return err
	}
	settings, err := projectfile.Parse(data)
	if err != nil {
		return fmt.Errorf("reading %s: %w", specPath, err)
	}
	for id, p := range settings.Profiles {
		if !filepath.IsAbs(p.Path) {
			return fmt.Errorf("reading %s: profile %s: give its path as an absolute path", specPath, id)
		}
	}
	s, err := store.Open(home)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Write(ctx, func(tx *store.Tx) error {
		_, err := service.ApplyProfiles(tx, "", projectfile.Settings{}, settings, "/", "/")
		return err
	})
}
