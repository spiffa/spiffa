package cloudflared

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// proxied are the hosts asked of the proxy TestMain names in the
// environment, which leads each one to the server proxyTo.
var (
	proxied = make(chan string, 10)
	proxyTo atomic.Pointer[string]
)

// net/http reads the environment's proxy once, so it is there before any
// test; a request to 127.0.0.1, as the other tests make, never goes to it.
func TestMain(m *testing.M) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied <- r.Method + " " + r.Host
		to := proxyTo.Load()
		if to == nil {
			http.Error(w, "no test asks for this", http.StatusBadGateway)
			return
		}
		out, err := net.Dial("tcp", *to)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		in, rest, err := http.NewResponseController(w).Hijack()
		if err != nil {
			out.Close()
			return
		}
		go func() { _, _ = io.Copy(out, rest); out.Close() }()
		_, _ = io.Copy(in, out)
		in.Close()
	}))
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		os.Unsetenv(name)
	}
	os.Setenv("HTTPS_PROXY", proxy.URL)
	os.Exit(m.Run())
}

// program is what the tests' release holds as its cloudflared.
var program = func() []byte {
	b := make([]byte, 300_000)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(b)
	return b
}()

func fileOf(b []byte) File {
	sum := sha256.Sum256(b)
	return File{int64(len(b)), hex.EncodeToString(sum[:])}
}

// archive is a .tgz with the file name holding b, after another file.
func archive(t *testing.T, name string, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	files := tar.NewWriter(zipped)
	for _, f := range []struct {
		name string
		b    []byte
	}{{"README", []byte("read me")}, {name, b}} {
		err := files.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f.name, Mode: 0o755, Size: int64(len(f.b))})
		if err == nil {
			_, err = files.Write(f.b)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(files.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// serve is a source of asset whose server, over HTTPS, answers with h, and
// the number of its requests.
func serve(t *testing.T, asset Asset, h http.HandlerFunc) (*source, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		h(w, r)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // a client that trusts it not
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s := newSource(srv.URL+"/", asset)
	s.transport.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	return s, &asked
}

// sends answers with b, its length told.
func sends(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		_, _ = w.Write(b)
	}
}

// chunked answers with b without telling how much it is.
func chunked(b []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		_, _ = w.Write(b)
	}
}

// holds tells what is in the folder of path but its lock, and fails the
// test unless that is the program at path, holding want, or with a nil want
// nothing.
func holds(t *testing.T, path string, want []byte) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	var names, wantNames []string
	for _, e := range entries {
		if e.Name() != ".cloudflared.lock" {
			names = append(names, e.Name())
		}
	}
	if want != nil {
		wantNames = []string{filepath.Base(path)}
	}
	if !slices.Equal(names, wantNames) {
		t.Errorf("the folder holds %v, want %v", names, wantNames)
	}
	if want == nil {
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the program is %d other bytes", len(got))
	}
}

func cloudflaredIn(t *testing.T) string {
	return filepath.Join(t.TempDir(), "home", "bin", "cloudflared")
}

// The release's file, or the program in its archive, becomes a program of
// this user's alone; while it comes it is none, and its progress is told.
// What is there already is not downloaded again; another version, a damaged
// copy and what a killed download left are replaced.
func TestGet(t *testing.T) {
	packed := archive(t, "cloudflared", program)
	inner := fileOf(program)
	for name, test := range map[string]struct {
		asset Asset
		sent  []byte
	}{
		"program": {Asset{Name: "cloudflared-linux-amd64", File: inner}, program},
		"archive": {Asset{Name: "cloudflared-darwin-arm64.tgz", File: fileOf(packed), Program: &inner}, packed},
	} {
		t.Run(name, func(t *testing.T) {
			s, asked := serve(t, test.asset, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/"+test.asset.Name {
					t.Errorf("asked for %s", r.URL)
				}
				sends(test.sent)(w, r)
			})
			path := cloudflaredIn(t)
			var last int64
			get := func() {
				t.Helper()
				last = 0
				got, err := s.get(t.Context(), path, func(done, total int64) {
					if done <= last || total != int64(len(test.sent)) {
						t.Errorf("told %d of %d bytes after %d", done, total, last)
					}
					last = done
					entries, err := os.ReadDir(filepath.Dir(path))
					if err != nil {
						t.Error(err)
					}
					for _, e := range entries {
						info, err := e.Info()
						if err != nil {
							t.Error(err)
						} else if runtime.GOOS != "windows" && e.Name() != "cloudflared" && info.Mode().Perm()&0o111 != 0 {
							t.Errorf("%s can be run before it is checked: %v", e.Name(), info.Mode())
						}
					}
				})
				if err != nil || got != path {
					t.Fatalf("got %q, %v", got, err)
				}
				holds(t, path, program)
				if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
					t.Errorf("the program's mode: %v, %v", info.Mode(), err)
				}
			}
			get()
			if last != int64(len(test.sent)) {
				t.Errorf("told of %d bytes at the end, of %d", last, len(test.sent))
			}
			get()
			if n := asked.Load(); n != 1 {
				t.Errorf("%d downloads for a copy that is there, want 1", n)
			}
			damaged := bytes.Clone(program)
			damaged[len(damaged)/2]++
			for i, old := range [][]byte{[]byte("another version"), damaged} {
				for _, file := range []string{path, filepath.Join(filepath.Dir(path), strings.Replace(partial, "*", "123", 1))} {
					if err := os.WriteFile(file, old, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				get()
				if n := asked.Load(); n != int32(i)+2 {
					t.Errorf("%d downloads after another copy, want %d", n, i+2)
				}
			}
		})
	}
}

// full is a disk with room for that many bytes more.
type full struct {
	io.Writer
	room int
}

func (f *full) Write(p []byte) (int, error) {
	n, err := f.Writer.Write(p[:min(len(p), f.room)])
	f.room -= n
	if err == nil && n < len(p) {
		err = syscall.ENOSPC
	}
	return n, err
}

// A download that is not the pinned file, or does not come whole over
// HTTPS, leaves nothing, and an earlier copy as it was; the error says what
// was wrong and how to do without it.
func TestGetRefuses(t *testing.T) {
	bare := Asset{Name: "cloudflared-linux-amd64", File: fileOf(program)}
	other := bytes.Clone(program)
	other[0]++
	inner := fileOf(program)
	packed := func(b []byte) Asset {
		return Asset{Name: "cloudflared-darwin-arm64.tgz", File: fileOf(b), Program: &inner}
	}
	stranger, changed, cut := archive(t, "dir/cloudflared", program), archive(t, "cloudflared", other), archive(t, "cloudflared", program[:1000])
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("asked over HTTP") }))
	defer plain.Close()
	silent := func(sent []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if sent != nil {
				w.Header().Set("Content-Length", strconv.Itoa(len(program)))
				_, _ = w.Write(sent)
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}
	}
	for name, test := range map[string]struct {
		asset Asset
		h     http.HandlerFunc
		set   func(*source)
		says  string
		fault Fault
	}{
		"another hash":         {bare, sends(other), nil, "its SHA-256 is " + fileOf(other).SHA256 + ", not " + inner.SHA256, Wrong},
		"short, told":          {bare, sends(program[:1000]), nil, "is 1000 bytes, not the 300000", Wrong},
		"short, not told":      {bare, chunked(program[:1000]), nil, "is 1000 bytes, not the 300000", Wrong},
		"long, not told":       {bare, chunked(append(bytes.Clone(program), 0)), nil, "larger than the 300000 bytes", Wrong},
		"nothing":              {bare, sends(nil), nil, "is 0 bytes, not the 300000", Wrong},
		"cut off":              {bare, func(w http.ResponseWriter, r *http.Request) { silentThenCut(w, program) }, nil, "the connection broke after", Broken},
		"missing":              {bare, http.NotFound, nil, "answered 404 Not Found", Failed},
		"sent on to http":      {bare, http.RedirectHandler(plain.URL+"/x?sig=secret", http.StatusFound).ServeHTTP, nil, "without HTTPS", Unreached},
		"sent round":           {bare, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path, http.StatusFound) }, nil, "too many times", Unreached},
		"an address of http":   {bare, sends(program), func(s *source) { s.base = plain.URL + "/" }, "is not HTTPS", Failed},
		"nobody answers":       {bare, sends(program), func(s *source) { s.base = "https://127.0.0.1:1/" }, "127.0.0.1:1 cannot be reached: is this machine on the internet? (", Unreached},
		"a stranger's server":  {bare, sends(program), func(s *source) { s.transport.TLSClientConfig = nil }, "certificate", Unreached},
		"stalls at once":       {bare, silent(nil), func(s *source) { s.stall = 200 * time.Millisecond }, "nothing came for 200ms", Broken},
		"stalls on the way":    {bare, silent(program[:100_000]), func(s *source) { s.stall = 200 * time.Millisecond }, "nothing came for 200ms", Broken},
		"full disk":            {bare, sends(program), func(s *source) { s.disk = func(w io.Writer) io.Writer { return &full{w, 100_000} } }, "no room on the disk", NoRoom},
		"archive: none in it":  {packed(stranger), sends(stranger), nil, "there is no cloudflared in it", Failed},
		"archive: another one": {packed(changed), sends(changed), nil, "its SHA-256 is " + fileOf(other).SHA256, Wrong},
		"archive: a short one": {packed(cut), sends(cut), nil, "it is 1000 bytes, not the 300000", Wrong},
		"archive: no archive":  {packed(program), sends(program), nil, "unpacking cloudflared-darwin-arm64.tgz", Failed},
		"archive: full disk": {packed(archive(t, "cloudflared", program)), sends(archive(t, "cloudflared", program)), func(s *source) {
			files := 0
			s.disk = func(w io.Writer) io.Writer {
				if files++; files == 1 {
					return w
				}
				return &full{w, 100_000}
			}
		}, "no room on the disk", NoRoom},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := serve(t, test.asset, test.h)
			if test.set != nil {
				test.set(s)
			}
			path := cloudflaredIn(t)
			for _, earlier := range [][]byte{nil, []byte("an earlier version")} {
				if earlier != nil {
					if err := os.WriteFile(path, earlier, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				got, err := s.get(t.Context(), path, nil)
				if err == nil || got != "" {
					t.Fatalf("got %q, %v", got, err)
				}
				for _, want := range []string{test.says, "downloading cloudflared " + Version, "install cloudflared yourself", "SPIFFA_CLOUDFLARED"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%q does not say %q", err, want)
					}
				}
				if e, ok := errors.AsType[*Error](err); !ok || e.Fault != test.fault {
					t.Errorf("%v is no fault %d", err, test.fault)
				} else if strings.Contains(e.Err.Error(), "yourself") {
					t.Errorf("the reason alone has the advice: %q", e.Err)
				}
				if strings.Contains(err.Error(), "secret") {
					t.Errorf("%q gives the signed address away", err)
				}
				holds(t, path, earlier)
			}
		})
	}
}

// silentThenCut sends the first part of b, then ends the connection.
func silentThenCut(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b[:100_000])
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

// A cancelled download ends at once with ctx's error, whether it was still
// waiting for the server, for its bytes or for another download, and leaves
// nothing.
func TestGetCancelled(t *testing.T) {
	bare := Asset{Name: "cloudflared-linux-amd64", File: fileOf(program)}
	for name, sent := range map[string]int{"before the first byte": 0, "on the way": 100_000} {
		t.Run(name, func(t *testing.T) {
			arrived := make(chan struct{})
			s, _ := serve(t, bare, func(w http.ResponseWriter, r *http.Request) {
				if sent > 0 {
					w.Header().Set("Content-Length", strconv.Itoa(len(program)))
					_, _ = w.Write(program[:sent])
					w.(http.Flusher).Flush()
				} else {
					close(arrived)
				}
				<-r.Context().Done()
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := cloudflaredIn(t)
			first := make(chan error, 1)
			var once sync.Once
			go func() {
				_, err := s.get(ctx, path, func(int64, int64) { once.Do(func() { close(arrived) }) })
				first <- err
			}()
			<-arrived

			waiting, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer stop()
			if _, err := s.get(waiting, path, nil); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("waiting for the other download: %v", err)
			}
			cancel()
			if err := <-first; !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "yourself") {
				t.Errorf("the cancelled download: %v", err)
			}
			holds(t, path, nil)
		})
	}

	// after the last byte, before it has its name
	s, _ := serve(t, bare, sends(program))
	ctx, cancel := context.WithCancel(t.Context())
	path := cloudflaredIn(t)
	_, err := s.get(ctx, path, func(done, total int64) {
		if done == total {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled at the last byte: %v", err)
	}
	holds(t, path, nil)
}

// Many at once make one download, and each gets its program.
func TestGetOnce(t *testing.T) {
	s, asked := serve(t, Asset{Name: "cloudflared-linux-amd64", File: fileOf(program)}, sends(program))
	path := cloudflaredIn(t)
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if _, err := s.get(t.Context(), path, nil); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if n := asked.Load(); n != 1 {
		t.Errorf("%d downloads, want 1", n)
	}
	holds(t, path, program)
}

// The download goes through the environment's proxy, and on to where the
// release's server sends it over HTTPS.
func TestGetThroughProxy(t *testing.T) {
	s, asked := serve(t, Asset{Name: "cloudflared-linux-amd64", File: fileOf(program)}, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "example.com" {
			http.Redirect(w, r, "https://files.example.com/signed", http.StatusFound)
			return
		}
		sends(program)(w, r)
	})
	to := strings.TrimSuffix(strings.TrimPrefix(s.base, "https://"), "/")
	proxyTo.Store(&to)
	defer proxyTo.Store(nil)
	s.base = "https://example.com/" // the test server's certificate is for it
	path := cloudflaredIn(t)
	if _, err := s.get(t.Context(), path, nil); err != nil {
		t.Fatal(err)
	}
	holds(t, path, program)
	if n := asked.Load(); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
	for _, want := range []string{"CONNECT example.com:443", "CONNECT files.example.com:443"} {
		if got := <-proxied; got != want {
			t.Errorf("the proxy was asked to %s, want %s", got, want)
		}
	}
}

// A system without a pinned file gets none, and is told how to bring its own.
func TestGetForUnknown(t *testing.T) {
	home := t.TempDir()
	_, err := GetFor(t.Context(), "plan9/mips", home, nil)
	if err == nil || !strings.Contains(err.Error(), "plan9/mips") || !strings.Contains(err.Error(), "SPIFFA_CLOUDFLARED") {
		t.Errorf("an unknown system: %v", err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("it left %v", entries)
	}
}
