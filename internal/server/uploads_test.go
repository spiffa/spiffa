package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tus/tusd/v2/pkg/filestore"
	"github.com/tus/tusd/v2/pkg/handler"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A request maker and a sender of the server's or a device's, so the tus
// requests carry the Host, X-Spiffa, Origin and cookie the other tests send.
type (
	makeRequest func(method, path string, body any) *http.Request
	sendRequest func(*http.Request) (*http.Response, []byte)
)

// unzipped is send for a client that accepts gzip, as a browser does: it
// reads a compressed answer's body as the browser shows it.
func unzipped(t *testing.T, send sendRequest) sendRequest {
	return func(req *http.Request) (*http.Response, []byte) {
		t.Helper()
		res, body := send(req)
		if res.Header.Get("Content-Encoding") != "gzip" {
			return res, body
		}
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
		}
		plain, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
		}
		return res, plain
	}
}

// tusRequest is a tus request as tus-js-client sends one, with gzip
// accepted as a browser accepts it.
func tusRequest(mk makeRequest, method, path string, body []byte) *http.Request {
	var reader any
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := mk(method, path, reader)
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Accept-Encoding", "gzip")
	if body != nil {
		req.Header.Set("Content-Type", "application/offset+octet-stream")
	}
	return req
}

// tusCreate asks for an upload of size bytes called name, with body, when
// not nil, as its first bytes (creation-with-upload).
func tusCreate(mk makeRequest, size int64, name string, body []byte) *http.Request {
	req := tusRequest(mk, http.MethodPost, "/api/uploads/", body)
	req.Header.Set("Upload-Length", strconv.FormatInt(size, 10))
	req.Header.Set("Upload-Metadata", "name "+base64.StdEncoding.EncodeToString([]byte(name)))
	return req
}

// tusPatch sends body at offset of the upload at path.
func tusPatch(mk makeRequest, path string, offset int64, body []byte) *http.Request {
	req := tusRequest(mk, http.MethodPatch, path, body)
	req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	return req
}

// uploadPath is the path of the upload a creation's Location names.
func uploadPath(t *testing.T, res *http.Response) string {
	t.Helper()
	u, err := url.Parse(res.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(u.Path, "/api/uploads/") || len(u.Path) == len("/api/uploads/") {
		t.Fatalf("the upload's Location %q: %v", res.Header.Get("Location"), err)
	}
	return u.Path
}

// tusUpload uploads data called "clip.mov" in PATCHes of chunk bytes after
// an empty creation, and returns the upload's path and the last answer.
func tusUpload(t *testing.T, mk makeRequest, send sendRequest, data []byte, chunk int) (string, *http.Response) {
	t.Helper()
	res, body := send(tusCreate(mk, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating an upload: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	for offset := 0; offset < len(data); offset += chunk {
		end := min(offset+chunk, len(data))
		res, body = send(tusPatch(mk, path, int64(offset), data[offset:end]))
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("PATCH at %d: %d %s", offset, res.StatusCode, body)
		}
	}
	return path, res
}

// blobOf is the Spiffa-Blob header of a finishing answer.
func blobOf(t *testing.T, res *http.Response) api.Blob {
	t.Helper()
	header := res.Header.Get("Spiffa-Blob")
	var b api.Blob
	if err := json.Unmarshal([]byte(header), &b); err != nil {
		t.Fatalf("Spiffa-Blob %q: %v", header, err)
	}
	return b
}

// offsetOf is an upload's offset as a HEAD answers it.
func offsetOf(t *testing.T, mk makeRequest, send sendRequest, path string) int64 {
	t.Helper()
	res, body := send(tusRequest(mk, http.MethodHead, path, nil))
	n, err := strconv.ParseInt(res.Header.Get("Upload-Offset"), 10, 64)
	if res.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("HEAD %s: %d %s, Upload-Offset %q", path, res.StatusCode, body, res.Header.Get("Upload-Offset"))
	}
	return n
}

func shaOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// patterned is n bytes that are not all alike.
func patterned(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i*7 + i/251)
	}
	return data
}

// entries are the names in dir.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

// Only the owner uploads, and only with X-Spiffa; tus answers at
// /api/uploads with and without the slash, so the prefix is stripped.
func TestUploadDoor(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	agent := s.agent("claude-code")
	res, body := unzipped(t, agent.send)(tusCreate(agent.request, 4, "a.txt", nil))
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "only the owner can upload files") {
		t.Errorf("an agent's upload: %d %s, want 403 only the owner can upload files", res.StatusCode, body)
	}

	req := tusCreate(s.request, 4, "a.txt", nil)
	req.Header.Del("X-Spiffa")
	res, body = send(req)
	if res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "missing X-Spiffa header") {
		t.Errorf("an upload without X-Spiffa: %d %s, want 403", res.StatusCode, body)
	}

	for _, path := range []string{"/api/uploads", "/api/uploads/"} {
		req := tusCreate(s.request, 4, "a.txt", nil)
		req.URL.Path = path
		res, body := send(req)
		if res.StatusCode != http.StatusCreated {
			t.Errorf("POST %s: %d %s, want 201", path, res.StatusCode, body)
		}
	}
}

// Location names the listener the upload was asked on, whatever forwarded
// headers the request carries.
func TestUploadLocationPerListener(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	cases := []struct {
		name    string
		mk      makeRequest
		send    sendRequest
		headers map[string]string
		want    string
	}{
		{"local", s.request, send, nil, "http://127.0.0.1:7720/api/uploads/"},
		{"remotely", paired.request, unzipped(t, paired.send), nil, "https://" + tunnelHost + "/api/uploads/"},
		{"remotely with X-Forwarded-Host", paired.request, unzipped(t, paired.send), map[string]string{"X-Forwarded-Host": "evil.example"}, "https://" + tunnelHost + "/api/uploads/"},
		{"remotely with Forwarded", paired.request, unzipped(t, paired.send), map[string]string{"Forwarded": "host=evil.example;proto=http"}, "https://" + tunnelHost + "/api/uploads/"},
		{"remotely with X-Forwarded-Proto", paired.request, unzipped(t, paired.send), map[string]string{"X-Forwarded-Proto": "http"}, "https://" + tunnelHost + "/api/uploads/"},
		{"local with X-Forwarded-Proto", s.request, send, map[string]string{"X-Forwarded-Proto": "https"}, "http://127.0.0.1:7720/api/uploads/"},
	}
	for _, c := range cases {
		req := tusCreate(c.mk, 4, "a.txt", nil)
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		res, body := c.send(req)
		location := res.Header.Get("Location")
		id, ok := strings.CutPrefix(location, c.want)
		if res.StatusCode != http.StatusCreated || !ok || id == "" || strings.Contains(id, "/") {
			t.Errorf("%s: %d %s, Location %q, want %s<id>", c.name, res.StatusCode, body, location, c.want)
		}
	}
}

// An upload in PATCHes ends in the store: its last answer tells the blob,
// which is recorded, touched and read-only, and nothing is left in
// tmp/uploads.
func TestUploadCompletesIntoStore(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(3 << 20)
	_, res := tusUpload(t, s.request, send, data, 1<<20)
	header := res.Header.Get("Spiffa-Blob")
	b := blobOf(t, res)
	if b.Hash != shaOf(data) || b.Size != int64(len(data)) || b.MIME != "video/quicktime" {
		t.Errorf("Spiffa-Blob %+v, want the bytes' SHA-256, size and video/quicktime", b)
	}
	if strings.ContainsAny(header, " \n") {
		t.Errorf("Spiffa-Blob %q is not compact JSON", header)
	}
	key, _ := hex.DecodeString(b.Hash)
	var touched any
	if err := s.st.Read().QueryRowContext(t.Context(), "SELECT touched FROM blobs WHERE hash = ?", key).Scan(&touched); err != nil || touched == nil {
		t.Errorf("the blob's row: touched %v, %v", touched, err)
	}
	info, err := os.Stat(filepath.Join(s.cfg.Home, "blobs", "sha256", b.Hash[:2], b.Hash[2:4], b.Hash))
	if err != nil || info.Mode().Perm() != 0o444 {
		t.Errorf("the stored file: %v, %v, want mode 0444", info, err)
	}
	if left := entries(t, files.UploadsDir(s.cfg.Home)); len(left) != 0 {
		t.Errorf("tmp/uploads after the upload: %v, want nothing", left)
	}
}

// A small file is one request: its creation carries its bytes.
func TestUploadSingleRequest(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(1 << 10)
	res, body := send(tusCreate(s.request, int64(len(data)), "notes.txt", data))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("the one POST: %d %s", res.StatusCode, body)
	}
	if b := blobOf(t, res); b.Hash != shaOf(data) || b.Size != int64(len(data)) {
		t.Errorf("Spiffa-Blob %+v, want the bytes' SHA-256", b)
	}
}

// The same bytes twice are one stored file.
func TestUploadDedupe(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(100 << 10)
	_, first := tusUpload(t, s.request, send, data, 64<<10)
	_, second := tusUpload(t, s.request, send, data, 64<<10)
	if a, b := blobOf(t, first), blobOf(t, second); a.Hash != shaOf(data) || b.Hash != a.Hash {
		t.Errorf("the two uploads: %s and %s, want %s", a.Hash, b.Hash, shaOf(data))
	}
	var stored int
	_ = filepath.WalkDir(filepath.Join(s.cfg.Home, "blobs"), func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			stored++
		}
		return err
	})
	if stored != 1 {
		t.Errorf("%d stored files, want 1", stored)
	}
}

// An empty file stores the empty blob.
func TestUploadEmptyFile(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	res, body := send(tusCreate(s.request, 0, "empty.txt", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("an empty upload: %d %s", res.StatusCode, body)
	}
	if b := blobOf(t, res); b.Hash != shaOf(nil) || b.Size != 0 {
		t.Errorf("Spiffa-Blob %+v, want the empty file's", b)
	}
}

// An upload half sent before the server stopped resumes on the next server
// on the same home.
func TestUploadResumesAfterRestart(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(2 << 20)
	half := int64(len(data) / 2)
	res, body := send(tusCreate(s.request, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	if res, body := send(tusPatch(s.request, path, 0, data[:half])); res.StatusCode != http.StatusNoContent {
		t.Fatalf("the first half: %d %s", res.StatusCode, body)
	}
	s.stop()

	next := newTestServerAt(t, s.cfg.Home)
	nextSend := unzipped(t, next.send)
	if got := offsetOf(t, next.request, nextSend, path); got != half {
		t.Fatalf("the offset after the restart: %d, want %d", got, half)
	}
	res, body = nextSend(tusPatch(next.request, path, half, data[half:]))
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("the second half: %d %s", res.StatusCode, body)
	}
	if b := blobOf(t, res); b.Hash != shaOf(data) {
		t.Errorf("Spiffa-Blob %+v, want %s", b, shaOf(data))
	}
}

// A PATCH whose client goes away mid-body keeps what arrived, and the
// upload finishes from there.
func TestUploadKilledPatchResumes(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(2 << 20)
	sent := 1 << 20
	res, body := send(tusCreate(s.request, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)

	pr, pw := io.Pipe()
	req := tusPatch(s.request, path, 0, nil)
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Body, req.ContentLength = pr, int64(len(data))
	go func() {
		_, _ = pw.Write(data[:sent])
		_ = pw.CloseWithError(io.ErrClosedPipe) // the client goes away
	}()
	if res, err := s.ts.Client().Do(req); err == nil {
		res.Body.Close()
		t.Fatalf("the killed PATCH answered %d", res.StatusCode)
	}

	for until := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		offset := offsetOf(t, s.request, send, path)
		if offset > int64(sent) {
			t.Fatalf("the offset after the killed PATCH: %d, want at most %d", offset, sent)
		}
		res, body = send(tusPatch(s.request, path, offset, data[offset:]))
		// the server may get to what the killed one sent only now: a client
		// then asks for the offset again
		if res.StatusCode != http.StatusConflict || time.Now().After(until) {
			break
		}
	}
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("the rest: %d %s", res.StatusCode, body)
	}
	if b := blobOf(t, res); b.Hash != shaOf(data) {
		t.Errorf("Spiffa-Blob %+v, want %s", b, shaOf(data))
	}
}

// One request's body is cut at 64 MiB, and what arrived is kept.
func TestUploadRequestCap(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := make([]byte, 64<<20+1)
	res, body := send(tusCreate(s.request, int64(len(data)), "big.bin", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	res, body = send(tusPatch(s.request, path, 0, data))
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a PATCH of 64 MiB + 1: %d %s, want 413", res.StatusCode, body)
	}
	if offset := offsetOf(t, s.request, send, path); offset > 64<<20 {
		t.Errorf("the offset after the cut: %d, want at most 64 MiB", offset)
	}
}

// An upload over SPIFFA_UPLOAD_MAX is refused as it is asked for.
func TestUploadOverMax(t *testing.T) {
	s := newTestServerAt(t, t.TempDir(), func(c *config.Config) { c.UploadMax = 1 << 20 })
	send := unzipped(t, s.send)
	res, body := send(tusCreate(s.request, 1<<20+1, "big.bin", nil))
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("an upload of 1048577 bytes, over 1048576: %d %s, want 413", res.StatusCode, body)
	}
}

// An upload needs its name, a plain one, and its length.
func TestUploadNeedsName(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	noName := tusCreate(s.request, 4, "", nil)
	noName.Header.Del("Upload-Metadata")
	slash := tusCreate(s.request, 4, "a/b.txt", nil)
	long := tusCreate(s.request, 4, strings.Repeat("a", 256), nil)
	deferred := tusCreate(s.request, 4, "a.txt", nil)
	deferred.Header.Del("Upload-Length")
	deferred.Header.Set("Upload-Defer-Length", "1")
	for _, c := range []struct {
		name string
		req  *http.Request
		want string
	}{
		{"no name", noName, "an upload needs its name"},
		{"a name with /", slash, "a file name is at most 255 bytes and has no /"},
		{"a name of 256 bytes", long, "a file name is at most 255 bytes and has no /"},
		{"a deferred length", deferred, "an upload needs its length"},
	} {
		res, body := send(c.req)
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s, want 400 %s", c.name, res.StatusCode, body, c.want)
		}
	}
	if left := entries(t, files.UploadsDir(s.cfg.Home)); len(left) != 0 {
		t.Errorf("tmp/uploads after the refusals: %v, want nothing", left)
	}
}

// An upload is never downloaded.
func TestUploadNoDownload(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := []byte("half of a secret file")
	res, body := send(tusCreate(s.request, int64(len(data))+10, "secret.txt", data))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	res, body = send(tusRequest(s.request, http.MethodGet, uploadPath(t, res), nil))
	if res.StatusCode == http.StatusOK || bytes.Contains(body, data) {
		t.Errorf("GET of an upload: %d %s, want no bytes", res.StatusCode, body)
	}
}

// failingStore makes the home's store, which holds nothing yet, refuse new
// files until restore: a file is where its folder was.
func failingStore(t *testing.T, home string) (restore func()) {
	t.Helper()
	dir := filepath.Join(home, "blobs", "sha256")
	if err := errors.Join(os.Remove(dir), os.WriteFile(dir, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := errors.Join(os.Remove(dir), os.Mkdir(dir, 0o700)); err != nil {
			t.Error(err)
		}
	}
}

// An upload the store cannot take answers 500, records nothing, and leaves
// its file for GC.
func TestUploadIngestFailure(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	failingStore(t, s.cfg.Home)
	data := patterned(100 << 10)
	res, body := send(tusCreate(s.request, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	res, body = send(tusPatch(s.request, path, 0, data))
	if res.StatusCode != http.StatusInternalServerError || res.Header.Get("Spiffa-Blob") != "" {
		t.Errorf("the finishing PATCH: %d %s, Spiffa-Blob %q, want 500 and none", res.StatusCode, body, res.Header.Get("Spiffa-Blob"))
	}
	var rows int
	if err := s.st.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM blobs").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("blob rows: %d, %v, want none", rows, err)
	}
	id := strings.TrimPrefix(path, "/api/uploads/")
	if _, err := os.Stat(filepath.Join(files.UploadsDir(s.cfg.Home), id)); err != nil {
		t.Errorf("the upload's file after the failure: %v, want it left for GC", err)
	}
	if !strings.Contains(s.log.String(), filepath.Join("blobs", "sha256")) {
		t.Errorf("the log %q does not tell why", s.log.String())
	}
}

// After a failed ingest the upload is complete and is never stored by a
// PATCH or HEAD; the page deletes it and uploads the file afresh.
func TestUploadRetryAfterIngestFailure(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	restore := failingStore(t, s.cfg.Home)
	data := patterned(100 << 10)
	res, body := send(tusCreate(s.request, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	if res, body := send(tusPatch(s.request, path, 0, data)); res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("the finishing PATCH: %d %s, want 500", res.StatusCode, body)
	}

	head, _ := send(tusRequest(s.request, http.MethodHead, path, nil))
	if head.Header.Get("Upload-Offset") != strconv.Itoa(len(data)) || head.Header.Get("Spiffa-Blob") != "" {
		t.Errorf("HEAD after the failure: Upload-Offset %q, Spiffa-Blob %q, want %d and none",
			head.Header.Get("Upload-Offset"), head.Header.Get("Spiffa-Blob"), len(data))
	}
	res, body = send(tusPatch(s.request, path, int64(len(data)), []byte{}))
	if res.StatusCode != http.StatusNoContent || res.Header.Get("Spiffa-Blob") != "" {
		t.Errorf("a PATCH of the complete upload: %d %s, Spiffa-Blob %q, want 204 and none", res.StatusCode, body, res.Header.Get("Spiffa-Blob"))
	}

	if res, body := send(tusRequest(s.request, http.MethodDelete, path, nil)); res.StatusCode != http.StatusNoContent {
		t.Errorf("DELETE of the upload: %d %s, want 204", res.StatusCode, body)
	}
	id := strings.TrimPrefix(path, "/api/uploads/")
	for _, name := range []string{id, id + ".info"} {
		if _, err := os.Stat(filepath.Join(files.UploadsDir(s.cfg.Home), name)); !os.IsNotExist(err) {
			t.Errorf("%s after the DELETE: %v, want it gone", name, err)
		}
	}

	restore()
	_, res = tusUpload(t, s.request, send, data, len(data))
	if b := blobOf(t, res); b.Hash != shaOf(data) {
		t.Errorf("the fresh upload's Spiffa-Blob %+v, want %s", b, shaOf(data))
	}
}

// A collection keeps an upload a request is writing, however old its
// files look, and asks that request to stop nothing: the PATCH then
// finishes and stores the file.
func TestGCKeepsUploadInProgress(t *testing.T) {
	s := newTestServer(t)
	send := unzipped(t, s.send)
	data := patterned(2 << 20)
	sent := 1 << 20
	res, body := send(tusCreate(s.request, int64(len(data)), "clip.mov", nil))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("creating: %d %s", res.StatusCode, body)
	}
	path := uploadPath(t, res)
	dir := files.UploadsDir(s.cfg.Home)
	id := strings.TrimPrefix(path, "/api/uploads/")

	pr, pw := io.Pipe()
	defer pw.Close()
	req := tusPatch(s.request, path, 0, nil)
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Body, req.ContentLength = pr, int64(len(data))
	type answer struct {
		res *http.Response
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		res, err := s.ts.Client().Do(req)
		answered <- answer{res, err}
	}()
	if _, err := pw.Write(data[:sent]); err != nil {
		t.Fatal(err)
	}
	// the request holds the lock and has written what arrived
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		_, lockErr := os.Stat(filepath.Join(dir, id+".lock"))
		info, err := os.Stat(filepath.Join(dir, id))
		if lockErr == nil && err == nil && info.Size() == int64(sent) {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("10 s into the PATCH: lock %v, bytes %v", lockErr, err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	for _, name := range []string{id, id + ".info", id + ".lock"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	r, err := s.srv.svc.CollectGarbage(t.Context(), time.Now(), false)
	if err != nil || r.Uploads != 0 {
		t.Errorf("the collection's report %+v, %v; want no upload", r, err)
	}
	for _, name := range []string{id, id + ".info"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s after the collection: %v, want it kept", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, id+".stop")); !os.IsNotExist(err) {
		t.Errorf("%s.stop after the collection: %v, want none", id, err)
	}

	if _, err := pw.Write(data[sent:]); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	a := <-answered
	if a.err != nil {
		t.Fatalf("the PATCH: %v", a.err)
	}
	res = a.res
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.Header.Get("Upload-Offset") != strconv.Itoa(len(data)) {
		t.Fatalf("the PATCH after the collection: %d, Upload-Offset %q, want 204 and %d", res.StatusCode, res.Header.Get("Upload-Offset"), len(data))
	}
	if b := blobOf(t, res); b.Hash != shaOf(data) {
		t.Errorf("Spiffa-Blob %+v, want %s", b, shaOf(data))
	}
}

// Health tells the most an upload may be on both listeners.
func TestHealthUploadMax(t *testing.T) {
	s := newTestServer(t)
	var h api.Health
	s.json(http.MethodGet, "/api/health", nil, http.StatusOK, &h)
	if h.UploadMax != config.DefaultUploadMax {
		t.Errorf("uploadMax locally: %d, want %d", h.UploadMax, config.DefaultUploadMax)
	}
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	var remotely struct {
		UploadMax int64 `json:"uploadMax"`
	}
	paired.json(http.MethodGet, "/api/health", nil, http.StatusOK, &remotely)
	if remotely.UploadMax != config.DefaultUploadMax {
		t.Errorf("uploadMax remotely: %d, want %d", remotely.UploadMax, config.DefaultUploadMax)
	}
}

// A finishing request whose body took longer than the request's bound
// still stores its file: by then the hook's context is cancelled (door's
// deadline, then tus's grace), and the store's work has a bound of its
// own.
func TestUploadStoredAfterSlowBody(t *testing.T) {
	s := newTestServer(t)
	dir := files.UploadsDir(s.cfg.Home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data := patterned(100 << 10)
	path := filepath.Join(dir, "slow")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".info", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), whoKey{}, service.Who{Principal: store.Owner(), Local: true}))
	cancel()
	res, err := s.srv.storeUpload(handler.HookEvent{Context: ctx, Upload: handler.FileInfo{
		ID: "slow", MetaData: handler.MetaData{"name": "clip.mov"},
		Storage: map[string]string{filestore.StorageKeyPath: path, filestore.StorageKeyInfoPath: path + ".info"},
	}})
	if err != nil {
		t.Fatalf("storing after the request's bound: %v", err)
	}
	var b api.Blob
	if err := json.Unmarshal([]byte(res.Header["Spiffa-Blob"]), &b); err != nil || b.Hash != shaOf(data) {
		t.Errorf("Spiffa-Blob %q (%v), want %s", res.Header["Spiffa-Blob"], err, shaOf(data))
	}
}
