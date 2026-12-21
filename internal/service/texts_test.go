package service_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A text is read from its blob, or from git for a text in git, keyed by
// what names its bytes for good; one over 2 MB is not read.
func TestTextFromBlobAndGit(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	dir := t.TempDir()
	notes := writeFile(t, dir, "notes.md", "# Notes\n")
	log := writeFile(t, dir, "run.log", "line\n")
	big := writeFile(t, dir, "big.txt", strings.Repeat("x", 2<<20+1))
	png := writeFile(t, dir, "front.png", "not text")
	publish(t, svc, agent, "notes", service.PublishInput{Kind: "text", Files: []service.FileInput{
		{Path: notes, Role: "text"}, {Path: log, Role: "attachment"}, {Path: big, Role: "text"}, {Path: png, Role: "image"}}})

	if f, err := svc.Text(ctx, "", "notes", 1, service.TextSel{Name: "notes.md"}); err != nil ||
		f != (service.TextFile{Name: "notes.md", MIME: "text/markdown", Source: "# Notes\n", Key: sha("# Notes\n")}) {
		t.Errorf("Text(notes.md) = %+v, %v", f, err)
	}
	if f, err := svc.Text(ctx, "", "notes", 1, service.TextSel{Role: "attachment", Name: "run.log"}); err != nil || f.MIME != "text/plain" || f.Source != "line\n" {
		t.Errorf("Text(run.log) = %+v, %v", f, err)
	}
	_, err := svc.Text(ctx, "", "notes", 1, service.TextSel{Name: "big.txt"})
	if kind, msg := service.Failure(err); kind != service.TooLarge || msg != "over 2 MB: download it" {
		t.Errorf("Text(big.txt) = %v, kind %v %q; want too large", err, kind, msg)
	}
	for name, sel := range map[string]service.TextSel{
		"a picture": {Name: "front.png"}, "no such file": {Name: "nope.md"}, "no name": {}, "another role": {Role: "image", Name: "notes.md"},
	} {
		if _, err := svc.Text(ctx, "", "notes", 1, sel); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Text of %s: %v, want invalid", name, err)
		}
	}
	if _, err := svc.Text(ctx, "", "notes", 2, service.TextSel{Name: "notes.md"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Text of v2: %v, want not found", err)
	}

	r, plan, second := planRepo(t)
	registerText(t, svc, "plan", plan, "")
	if f, err := svc.Text(ctx, "", "plan", 1, service.TextSel{Name: "plan.md"}); err != nil ||
		f != (service.TextFile{Name: "plan.md", MIME: "text/markdown", Source: "# Plan\n\ntwo\n", Key: second + ":docs/plan.md", Commit: second}) {
		t.Errorf("Text of the text in git = %+v, %v", f, err)
	}
	r.Commit("docs/plan.md", strings.Repeat("y", 2<<20+1), "plan too big")
	if _, err := svc.GetAsset(ctx, "", "plan"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Text(ctx, "", "plan", 2, service.TextSel{Name: "plan.md"}); !isTooLarge(err) {
		t.Errorf("Text of a text in git over 2 MB: %v, want too large", err)
	}
}

func isTooLarge(err error) bool {
	kind, _ := service.Failure(err)
	return kind == service.TooLarge
}
