package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// An agent may not upload files through tus; the owner may.
func TestMayUpload(t *testing.T) {
	svc, _ := newService(t)
	err := svc.MayUpload(agent)
	if !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can upload files" {
		t.Errorf("MayUpload(agent) = %v, want ErrForbidden: only the owner can upload files", err)
	}
	if err := svc.MayUpload(owner); err != nil {
		t.Errorf("MayUpload(owner) = %v", err)
	}
}

// A finished upload is stored and recorded for the owner only: an agent's
// finish stores nothing and leaves the file where it is.
func TestFinishUploadIsOwners(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig
	cfg.Home = home
	svc := service.New(cfg, st, fs)
	path := writeFile(t, files.TmpDir(home), "upload-id", "uploaded bytes")
	hash := sha("uploaded bytes")

	_, err = svc.FinishUpload(t.Context(), agent, path, "notes.txt")
	if !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can upload files" {
		t.Errorf("FinishUpload as an agent = %v, want ErrForbidden: only the owner can upload files", err)
	}
	if _, err := st.Blob(t.Context(), hash); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the blob after an agent's finish: %v, want no row", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the upload after an agent's finish: %v, want it left", err)
	}

	b, err := svc.FinishUpload(t.Context(), owner, path, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if want := (api.Blob{Hash: hash, Size: 14, MIME: "text/plain"}); b != want {
		t.Errorf("FinishUpload = %+v, want %+v", b, want)
	}
	if _, err := st.Blob(t.Context(), hash); err != nil {
		t.Errorf("the blob's row: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the upload after the owner's finish: %v, want it moved into the store", err)
	}
}

// BenchmarkIngestOwnedLarge times the store's ingest of a 2 GiB upload, as
// a finished tus upload is stored (FinishUpload), on the disk of
// spiffa-test/p5-t9 in the user's cache folder. Set SPIFFA_BENCH_BIG=1 to run it; it
// removes its file afterwards.
func BenchmarkIngestOwnedLarge(b *testing.B) {
	if os.Getenv("SPIFFA_BENCH_BIG") != "1" {
		b.Skip("set SPIFFA_BENCH_BIG=1 to ingest a 2 GiB file")
	}
	const size = 2 << 30
	base := filepath.Join(filepath.Dir(derivetest.Cache()), "p5-t9")
	if err := os.MkdirAll(base, 0o700); err != nil {
		b.Fatal(err)
	}
	home, err := os.MkdirTemp(base, "bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(home) })
	fs, err := files.Open(home)
	if err != nil {
		b.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for i := range chunk {
		chunk[i] = byte(i * 31)
	}
	for n := 0; b.Loop(); n++ {
		b.StopTimer()
		path := filepath.Join(files.TmpDir(home), "big")
		f, err := os.Create(path)
		if err != nil {
			b.Fatal(err)
		}
		chunk[0] = byte(n) // a new hash each round, so each is a rename
		for written := 0; written < size; written += len(chunk) {
			if _, err := f.Write(chunk); err != nil {
				b.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		blob, err := fs.IngestOwned(b.Context(), path, "big.mov")
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := os.Remove(fs.Path(blob.Hash)); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
