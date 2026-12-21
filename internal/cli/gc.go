package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
)

// The garbage collection's schedule in spiffa serve: the first a while after
// the start, which stays quick, then every 6 hours, each followed by a
// scrub that hashes up to 2 GiB of the stored files again.
const (
	gcFirst     = 10 * time.Minute
	gcEvery     = 6 * time.Hour
	scrubBudget = 2 << 30
)

// collect runs the garbage collection, then the scrub, on their schedule
// until ctx ends, and logs what each did.
func collect(ctx context.Context, svc *service.Service) {
	wait := time.NewTimer(gcFirst)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		r, err := svc.CollectGarbage(ctx, time.Now(), false)
		if err != nil && ctx.Err() == nil {
			log.Printf("garbage collection: %v", err)
		} else if err == nil {
			var said []string
			for _, c := range gcCounts(r) {
				said = append(said, fmt.Sprintf("%s %d", c.name, c.n))
			}
			log.Printf("garbage collection removed %s", strings.Join(said, ", "))
		}
		scrubbed, err := svc.Scrub(ctx, scrubBudget)
		if err != nil && ctx.Err() == nil {
			log.Printf("scrub: %v", err)
		} else if err == nil {
			log.Printf("scrub: %d files, %d bytes hashed again; %d corrupt", scrubbed.Blobs, scrubbed.Bytes, scrubbed.Corrupt)
		}
		wait.Reset(gcEvery)
	}
}

// gcCount is one count of what a collection removed, by its name.
type gcCount struct {
	name string
	n    int64
}

// gcCounts are the counts of what a collection removed.
func gcCounts(r api.GCReport) []gcCount {
	return []gcCount{{"blobs", int64(r.Blobs)}, {"files", int64(r.Files)}, {"partial uploads", int64(r.Uploads)}, {"bytes", r.Bytes}, {"thumbnails and previews", int64(r.Derivatives)},
		{"profile builds", int64(r.Builds)}, {"pairing codes", int64(r.PairingCodes)}, {"unseen devices", int64(r.Devices)}, {"held feedback", int64(r.Held)}}
}

// gc collects garbage now, the owner's: with --dry-run, anyone's, it says
// what a collection would remove, and removes nothing.
func (c *command) gc(ctx context.Context) error {
	if len(c.opts.args) != 0 {
		return errors.New("usage: spiffa gc [--dry-run]")
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	var r api.GCReport
	if err := c.client.Do(ctx, http.MethodPost, "/api/gc", service.GCInput{DryRun: c.has("dry-run")}, &r); err != nil {
		return err
	}
	said := []string{"Garbage collected:"}
	if c.has("dry-run") {
		said[0] = "A dry run: nothing was removed. A collection now would remove:"
	}
	for _, count := range gcCounts(r) {
		said = append(said, fmt.Sprintf("  %-18s %d", count.name, count.n))
	}
	c.println(said...)
	return nil
}

var errPurgeUsage = errors.New("usage: spiffa purge ASSET N")

// purge purges the files of version N of an asset, the owner's.
func (c *command) purge(ctx context.Context) error {
	if len(c.opts.args) != 2 {
		return errPurgeUsage
	}
	slug := c.opts.args[0]
	n, err := strconv.Atoi(c.opts.args[1])
	if err != nil || n < 1 {
		return errPurgeUsage
	}
	if err := c.connect(ctx); err != nil {
		return err
	}
	if err := c.client.Do(ctx, http.MethodPost, assetPath(slug)+"/-/versions/"+strconv.Itoa(n)+"/purge", nil, nil); err != nil {
		return err
	}
	c.println(fmt.Sprintf("Purged the files of %s v%d: the next garbage collection a day on removes them; the version and its threads stay.", slug, n))
	return nil
}
