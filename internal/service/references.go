package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// referenceExts are the extensions of the pictures a reference is saved
// as, by MIME type.
var referenceExts = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp"}

// MarkReference saves a picture of a thread, hash, as a reference asset:
// an attachment of one of its comments, or its preview (Preview). The
// picture becomes the image asset <asset>-ref-<n>, the lowest n free, with
// a version 1 by the owner, linked from the thread's asset (reference). Its
// file is written to <referencePath>/<slug>.<ext> in the checkout
// writeTarget picks for the thread's asset's latest version, the folder
// made when it is missing, and its entry is added to that checkout's
// assets.json, accepted at version 1 for use reference. It holds that
// file's lock (lockAssetsFile) from its read to the mark's record, so that
// marks at once pick their own slugs. A mark that fails once it published
// the asset archives it. Only the owner marks; a picture marked already
// gives its mark.
func (s *Service) MarkReference(ctx context.Context, who Who, threadID, hash string) (api.ReferenceMark, error) {
	if err := ownerOnly(who, "mark a reference"); err != nil {
		return api.ReferenceMark{}, err
	}
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	if m, err := s.st.ReferenceMark(ctx, th.ID, hash); err == nil {
		return apiMark(m), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return api.ReferenceMark{}, err
	}
	if err := s.checkThreadPicture(ctx, th, hash); err != nil {
		return api.ReferenceMark{}, err
	}
	blob, err := s.st.Blob(ctx, hash)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	ext, ok := referenceExts[blob.MIME]
	if !ok {
		return api.ReferenceMark{}, invalidf("the picture is %s: a reference is a PNG, JPEG or WebP picture", blob.MIME)
	}
	asset, err := s.assetByID(ctx, th.AssetID)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	if !writable(asset) {
		return api.ReferenceMark{}, invalidf("%s is a part, a code review or in no project: mark the picture on its whole asset", asset.Slug)
	}
	p, folder, err := s.assetTarget(ctx, asset)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	defer s.lockAssetsFile(p, folder)()
	if m, err := s.st.ReferenceMark(ctx, th.ID, hash); err == nil { // marked while this one waited
		return apiMark(m), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return api.ReferenceMark{}, err
	}
	data, f, err := s.readAssets(ctx, p, folder)
	if err != nil {
		_, err = notWritten(p, assetsWrite(p, folder), err)
		return api.ReferenceMark{}, err
	}
	if !filepath.IsLocal(filepath.FromSlash(f.ReferencePath)) {
		return api.ReferenceMark{}, invalidf("the referencePath %q of %s is not a folder inside the checkout", f.ReferencePath, p.AssetsPath)
	}
	slug, rel, err := s.freeReference(ctx, asset.Project, folder, f, asset.Slug, ext)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	entry := assetsfile.AddEntry{Entry: assetsfile.Entry{ID: uuid.NewV7().String(), Name: slug, Kind: "image", Use: "reference",
		Status: "accepted", Version: 1, Files: []string{rel}}}
	if _, err := assetsfile.Apply(data, entry); err != nil {
		_, err = notWritten(p, assetsWrite(p, folder), err)
		return api.ReferenceMark{}, err
	}
	held := heldFor(p, folder) // the main checkout: the picture waits with its entry for a branch
	if !held {
		if err := makeFolder(folder, f.ReferencePath); err != nil {
			return api.ReferenceMark{}, err
		}
	}

	if _, err := s.Publish(ctx, who, "", slug, PublishInput{Kind: "image", Project: asset.Project, Folder: folder,
		Files: []FileInput{{Hash: hash, Role: "image", Name: path.Base(rel)}}}); err != nil {
		return api.ReferenceMark{}, err
	}
	ref, err := s.st.AssetBySlug(ctx, asset.Project, slug)
	if err != nil {
		return api.ReferenceMark{}, err
	}
	// a mark that fails from here on archives the asset it published, so
	// that no reference outside assets.json stays in the asset list
	unpublish := func(err error) (api.ReferenceMark, error) {
		if aerr := s.st.Write(ctx, func(tx *store.Tx) error { return tx.ArchiveAsset(ref.ID, who.Principal.ID) }); aerr != nil {
			log.Printf("archiving %s after its mark failed: %v", slug, aerr)
		}
		return api.ReferenceMark{}, err
	}
	v, err := s.version(ctx, ref, 1)
	if err != nil {
		return unpublish(err)
	}
	picture := filepath.Join(folder, filepath.FromSlash(rel))
	a := act{who: who, why: "reference"}
	sum := hash // a blob's hash is the SHA-256 of its bytes
	if held {
		a.pictures = map[string]pendingPicture{entry.Entry.ID: {Path: rel, Hash: hash}}
	} else if sum, err = s.savePicture(hash, picture); err != nil {
		return unpublish(err)
	}
	w, err := s.editLocked(ctx, p, folder, a, entry)
	if err != nil {
		if !held {
			os.Remove(picture)
		}
		return unpublish(err)
	}
	if !held {
		w.Files = append(w.Files, rel)
		w.Message = fmt.Sprintf("%s and %s updated in %s: commit them with your work", p.AssetsPath, rel, folder)
	}
	m := store.ReferenceMark{ID: uuid.NewV7().String(), ThreadID: th.ID, BlobHash: hash, AssetID: ref.ID, Folder: folder, Path: rel,
		Hash: sum, CreatedBy: who.Principal.ID, AssetSlug: slug}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.BindEntry(ref.ID, entry.Entry.ID); err != nil {
			return err
		}
		if err := tx.SetEntryVersion(v.ID, 1); err != nil {
			return err
		}
		if _, err := tx.AddLink(store.Link{FromAsset: asset.ID, ToAsset: ref.ID, Type: "reference", CreatedBy: who.Principal.ID}); err != nil {
			return err
		}
		if m, err = tx.AddReferenceMark(m); err != nil {
			return err
		}
		_, err := emitWritten(tx, who, asset.ID, w, "reference")
		return err
	})
	out := apiMark(m)
	out.Write = w
	return out, err
}

// checkThreadPicture refuses a hash that is neither an attachment of one
// of the thread's comments nor its preview.
func (s *Service) checkThreadPicture(ctx context.Context, th store.Thread, hash string) error {
	for _, c := range th.Comments {
		if slices.ContainsFunc(c.Attachments, func(a store.Attachment) bool { return a.Hash == hash }) {
			return nil
		}
	}
	if p, err := s.Preview(ctx, th.ID); err != nil {
		return err
	} else if p.State == "done" && p.Hash == hash {
		return nil
	}
	return invalidf("%s is not a picture of thread %s", hash, th.ID[:8])
}

// freeReference is the first reference slug of the asset, <slug>-ref-<n>,
// that no asset, no entry of f and nothing in its referencePath in folder
// has, and the path of its picture there.
func (s *Service) freeReference(ctx context.Context, project, folder string, f *assetsfile.File, slug, ext string) (string, string, error) {
	for n := 1; ; n++ {
		ref := fmt.Sprintf("%s-ref-%d", slug, n)
		rel := path.Join(f.ReferencePath, ref+"."+ext)
		_, err := s.st.AssetBySlug(ctx, project, ref)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", "", err
		}
		_, named := f.ByName(ref)
		_, statErr := os.Lstat(filepath.Join(folder, filepath.FromSlash(rel)))
		if err != nil && !named && statErr != nil { // no file there, or no folder (makeFolder)
			return ref, rel, nil
		}
	}
}

// makeFolder makes the reference folder rel in the checkout folder, and
// its parents, when they are missing; a file in their place is refused.
func makeFolder(folder, rel string) error {
	err := os.MkdirAll(filepath.Join(folder, filepath.FromSlash(rel)), 0o755)
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, fs.ErrExist) {
		return kindError{fmt.Sprintf("%s is not a folder in %s", rel, folder), store.ErrConflict}
	}
	return err
}

// savePicture writes the blob hash to the new file at dst, and gives the
// SHA-256 of the bytes written.
func (s *Service) savePicture(hash, dst string) (string, error) {
	src, err := s.fs.Open(hash)
	if err != nil {
		return "", err
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// UnmarkReference undoes the mark of the picture hash on a thread: the
// reference's entry is removed from the checkout's assets.json, and its id
// from the refs of that file's decisions (dropRef), and its
// picture too, unless the checkout's HEAD has it or its bytes are not
// those the mark wrote; the message then ends "; kept <path>: committed or
// edited since". The reference asset stays in Spiffa. Only the owner
// unmarks.
func (s *Service) UnmarkReference(ctx context.Context, who Who, threadID, hash string) (api.AssetsWrite, error) {
	if err := ownerOnly(who, "unmark a reference"); err != nil {
		return api.AssetsWrite{}, err
	}
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	m, err := s.st.ReferenceMark(ctx, th.ID, hash)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	ref, err := s.assetByID(ctx, m.AssetID)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	p, err := s.st.Project(ctx, ref.Project)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	w := assetsWrite(p, m.Folder)
	defer s.lockAssetsFile(p, m.Folder)()
	switch _, f, err := s.readAssets(ctx, p, m.Folder); {
	case errors.Is(err, fs.ErrNotExist): // no file, so no entry
	case err != nil:
		return notWritten(p, w, err)
	case ref.EntryID != "":
		var edits []assetsfile.Edit
		if _, ok := f.ByID(ref.EntryID); ok {
			edits = append(edits, assetsfile.RemoveEntry{ID: ref.EntryID})
		}
		edits = append(edits, dropRef(f, ref.EntryID)...)
		if len(edits) > 0 {
			if w, err = s.editLocked(ctx, p, m.Folder, act{who: who, why: "unreference"}, edits...); err != nil {
				return w, err
			}
		}
	}
	if w.Message == "" {
		w.Files = nil
		w.Message = fmt.Sprintf("%s in %s has no entry %s", p.AssetsPath, m.Folder, ref.Slug)
	}
	switch removed, err := removePicture(ctx, p, m); {
	case err != nil:
		return w, err
	case !removed:
		w.Message += fmt.Sprintf("; kept %s: committed or edited since", m.Path)
	}
	return w, s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.DeleteReferenceMark(m.ID); err != nil {
			return err
		}
		_, err := emitWritten(tx, who, th.AssetID, w, "unreference")
		return err
	})
}

// dropRef is the edits that take the reference entry id out of the refs
// of every decision of f's other entries.
func dropRef(f *assetsfile.File, id string) []assetsfile.Edit {
	var edits []assetsfile.Edit
	seen := map[string]bool{}
	for _, e := range f.Assets {
		if e.ID == id || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		decisions := slices.Clone(e.Decisions)
		dropped := false
		for i, d := range decisions {
			if slices.Contains(d.Refs, id) {
				decisions[i].Refs = slices.DeleteFunc(slices.Clone(d.Refs), func(r string) bool { return r == id })
				dropped = true
			}
		}
		if dropped {
			edits = append(edits, setDecisions(e.ID, decisions))
		}
	}
	return edits
}

// removePicture removes the picture the mark wrote, unless its checkout's
// HEAD has it or its bytes changed since; it tells whether it is gone. A
// picture already gone is.
func removePicture(ctx context.Context, p store.Project, m store.ReferenceMark) (bool, error) {
	full := filepath.Join(m.Folder, filepath.FromSlash(m.Path))
	data, err := os.ReadFile(full)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if p.ID != p.Main { // with git
		committed, err := git.HasFile(ctx, m.Folder, "HEAD", m.Path)
		if err != nil || committed {
			return false, nil
		}
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != m.Hash {
		return false, nil
	}
	return true, os.Remove(full)
}

// apiMark is the mark m as the API answers it, with no write.
func apiMark(m store.ReferenceMark) api.ReferenceMark {
	return api.ReferenceMark{ID: m.ID, Thread: m.ThreadID, Hash: m.BlobHash, Asset: m.AssetSlug, Folder: m.Folder, Path: m.Path}
}

// addReferences adds to each thread its reference marks.
func (s *Service) addReferences(ctx context.Context, threads []api.Thread) error {
	ids := make([]string, len(threads))
	for i, th := range threads {
		ids[i] = th.ID
	}
	marks, err := s.st.ReferenceMarks(ctx, ids)
	if err != nil {
		return err
	}
	for _, m := range marks {
		i := slices.IndexFunc(threads, func(th api.Thread) bool { return th.ID == m.ThreadID })
		threads[i].References = append(threads[i].References, apiMark(m))
	}
	return nil
}
