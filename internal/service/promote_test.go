package service_test

import (
	"errors"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// Promote changes only a draft. A version that is not a draft and is not
// the asset's newest is refused as a store.ErrConflict that names the
// newest, so no caller answers it as the newest version; promoting
// the newest again, as a retry does, answers it unchanged.
func TestPromoteRefusesAnOlderVersion(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	publish(t, svc, agent, "char-06", service.PublishInput{
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "v2"), Role: "image"}}})
	d := publish(t, svc, agent, "char-06", service.PublishInput{Draft: true,
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "a draft"), Role: "image"}}})
	if d.Number != 3 {
		t.Fatalf("the draft is v%d, want v3", d.Number)
	}
	_, err := svc.Promote(ctx, agent, "", "char-06", 1)
	if want := "v1 is not a draft: promote leaves it as it is, and the newest version is v2"; !errors.Is(err, store.ErrConflict) || err.Error() != want {
		t.Errorf("promoting v1: %v, want the 409 %q", err, want)
	}
	v, err := svc.Promote(ctx, agent, "", "char-06", 2)
	if err != nil || v.Number != 2 || v.Draft {
		t.Errorf("promoting the newest v2 again: v%d (draft %v), %v; want v2 as it is", v.Number, v.Draft, err)
	}
	a, err := svc.GetAsset(ctx, "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	if a.Latest == nil || a.Latest.Number != 2 {
		t.Errorf("the newest version after the refused promote is %+v, want v2", a.Latest)
	}
}
