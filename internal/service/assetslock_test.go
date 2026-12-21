package service_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/service"
)

// Approves of one version at once raise its entry's version once, and map
// the version to it.
func TestConcurrentApprovesOfOneVersionBumpOnce(t *testing.T) {
	svc, st := newService(t)
	r, project := committedAssets(t, svc, entry(idFig06, "char-06", "accepted", 4))
	publishModel(t, svc, "char-06", r.Dir, "glTF 1")
	syncProject(t, svc, project)

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := range 6 {
		wg.Go(func() {
			v, err := svc.AddVerdict(t.Context(), owner, "", "char-06", 1, service.VerdictInput{Value: "approved", ClientID: fmt.Sprint("c", i)})
			if err == nil && v.AssetsFile != nil && v.AssetsFile.Error != "" {
				err = fmt.Errorf("%s", v.AssetsFile.Error)
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("an approve: %v", err)
		}
	}
	if e, _ := seen(t, svc, project).ByID(idFig06); e.Status != "accepted" || e.Version != 5 {
		t.Errorf("the entry = %+v, want accepted v5", e)
	}
	a := assetOf(t, st, "char-06")
	if v, _ := st.VersionByNumber(t.Context(), a.ID, 1); v.EntryVersion != 5 {
		t.Errorf("v1 maps to %d, want 5", v.EntryVersion)
	}
}

// Approves of several assets at once in one checkout's file each keep
// their edit: none is lost to another's.
func TestConcurrentApprovesInOneFileKeepEveryEdit(t *testing.T) {
	svc, _ := newService(t)
	var entries []assetsfile.Entry
	for i := range 6 {
		entries = append(entries, entry(fmt.Sprintf("0193a4f0-0000-7000-8000-%012d", 900+i), fmt.Sprintf("char-%02d", i), "wip", 0))
	}
	r, project := committedAssets(t, svc, entries...)
	for _, e := range entries {
		publishModel(t, svc, e.Name, r.Dir, "glTF "+e.Name)
	}
	syncProject(t, svc, project)

	var wg sync.WaitGroup
	for _, e := range entries {
		wg.Go(func() {
			if v, err := svc.AddVerdict(t.Context(), owner, "", e.Name, 1, service.VerdictInput{Value: "approved"}); err != nil || v.AssetsFile == nil || v.AssetsFile.Error != "" {
				t.Errorf("approving %s: %+v, %v", e.Name, v.AssetsFile, err)
			}
		})
	}
	wg.Wait()
	f := seen(t, svc, project)
	for _, e := range entries {
		if got, _ := f.ByID(e.ID); got.Status != "accepted" || got.Version != 1 {
			t.Errorf("%s = %+v, want accepted v1", e.Name, got)
		}
	}
}

// Two pictures of one thread marked at once become two references, each
// with its own slug and entry.
func TestConcurrentMarksPickTheirOwnSlugs(t *testing.T) {
	svc, _ := newService(t)
	r, th, first := pictureThread(t, svc, "hat.png", "png of the hat")
	pic := writeFile(t, t.TempDir(), "cap.png", "png of the cap")
	c, err := svc.Reply(t.Context(), owner, th.ID, service.ReplyInput{Body: "or this",
		Attachments: []service.AttachmentInput{service.PathAttachment(pic, "", "")}})
	if err != nil {
		t.Fatal(err)
	}
	second := c.Attachments[0].Hash

	var wg sync.WaitGroup
	for _, hash := range []string{first, second} {
		wg.Go(func() {
			if _, err := svc.MarkReference(t.Context(), owner, th.ID, hash); err != nil {
				t.Errorf("marking %s: %v", hash, err)
			}
		})
	}
	wg.Wait()
	var names []string
	for _, e := range parsed(t, r.Dir).Assets {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	if want := []string{"char-06", "char-06-ref-1", "char-06-ref-2"}; !slices.Equal(names, want) {
		t.Errorf("the entries = %v, want %v", names, want)
	}
}
