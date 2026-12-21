package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/spiffa/spiffa/internal/files"
)

// openTest opens a store in a fresh home that is closed when the test ends.
func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "home"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// mustAsset creates an asset or fails the test.
func mustAsset(t *testing.T, s *Store, a Asset) Asset {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		a, err = tx.CreateAsset(a)
		return err
	})
	if err != nil {
		t.Fatalf("creating %s: %v", a.Slug, err)
	}
	return a
}

// mustVersion adds a version or fails the test.
func mustVersion(t *testing.T, s *Store, v Version) Version {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		v, err = tx.AddVersion(v)
		return err
	})
	if err != nil {
		t.Fatalf("adding a version: %v", err)
	}
	return v
}

// oldAsset adds an asset as the code before 00051 wrote it, with no
// category and no look at the aliases, for a database migrated before then.
func oldAsset(t *testing.T, s *Store, a Asset) Asset {
	t.Helper()
	a.ID, a.Created = newID(), Now()
	err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec(`INSERT INTO assets (id, slug, kind, name, description, project, meta, code_key, created, active, created_by)
			VALUES (?, ?, ?, ?, ?, ?, '{}', ?, ?, ?, ?)`,
			a.ID, a.Slug, a.Kind, a.Name, a.Description, a.Project, orNull(a.CodeKey), a.Created, a.Created, orNull(a.CreatedBy))
	})
	if err != nil {
		t.Fatalf("creating %s: %v", a.Slug, err)
	}
	return a
}

// oldVersion adds the asset's next version as the code before 00029 wrote
// it, with no folder or branch, for a database migrated before then.
func oldVersion(t *testing.T, s *Store, v Version) Version {
	t.Helper()
	v.ID, v.Created = newID(), Now()
	err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.tx.QueryRowContext(tx.ctx, "SELECT coalesce(max(number), 0) + 1 FROM versions WHERE asset_id = ?", v.AssetID).Scan(&v.Number); err != nil {
			return err
		}
		return tx.exec(`INSERT INTO versions (id, asset_id, number, note, author_id, source, profile, draft, created) VALUES (?, ?, ?, '', ?, '{}', ?, 0, ?)`,
			v.ID, v.AssetID, v.Number, orNull(v.AuthorID), jsonOr(v.Profile), v.Created)
	})
	if err != nil {
		t.Fatalf("adding a version: %v", err)
	}
	return v
}

// mustExec runs SQL inside a write, for rows the store has no function for yet.
func mustExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.tx.ExecContext(t.Context(), query, args...)
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// write runs fn in a write and returns what it returns.
func write[T any](t *testing.T, s *Store, fn func(tx *Tx) (T, error)) (T, error) {
	t.Helper()
	var out T
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}

// must runs fn in a write and returns its result, or fails the test.
func must[T any](t *testing.T, s *Store, fn func(tx *Tx) (T, error)) T {
	t.Helper()
	out, err := write(t, s, fn)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// tick waits until Now moves on, so the next write gets a later time.
func tick() {
	for start := Now(); Now() == start; {
	}
}

// eventTypes lists the types of every event so far, oldest first.
func eventTypes(t *testing.T, s *Store) []string {
	t.Helper()
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Check finds a database that Open could not use, and writes nothing: one
// that is there and sound, or a home without one, is fine.
func TestCheckFindsADatabaseThatCannotBeUsed(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := Check(t.Context(), home, "1.0.0"); err != nil {
		t.Errorf("no home: %v", err)
	}
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), home, "1.0.0"); err != nil {
		t.Errorf("a database a server has open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "spiffa.db")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), home, "1.0.0"); err != nil {
		t.Errorf("a sound database: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the check changed the database (%v)", err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("no database "), 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), home, "1.0.0"); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("a file that is no database: %v, want it named", err)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // no mode keeps this user from a file of its own
	}
	if err := errors.Join(os.WriteFile(path, before, 0o600), os.Chmod(path, 0o400)); err != nil {
		t.Fatal(err)
	}
	if err := Check(t.Context(), home, "1.0.0"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a database this user may not write: %v", err)
	}
}

func TestOpenMigratesAndSeedsPrincipals(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()

	if info, err := os.Stat(home); err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("home: %v, %v; want a 0700 directory", info, err)
	}
	if _, err := os.Stat(filepath.Join(home, "spiffa.db")); err != nil {
		t.Fatal(err)
	}

	got, err := s.Principals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Principal{
		{ID: "owner", Kind: "owner", Name: "You"},
		{ID: "claude-code", Kind: "agent", Name: "Claude Code"},
		{ID: "codex", Kind: "agent", Name: "Codex"},
		{ID: "spiffa", Kind: "agent", Name: "Spiffa"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("principals = %v, want %v", got, want)
	}

	pragma := func(q func(string) *sql.Row, name string) string {
		t.Helper()
		var v string
		if err := q("PRAGMA " + name).Scan(&v); err != nil {
			t.Fatalf("PRAGMA %s: %v", name, err)
		}
		return v
	}
	read := func(q string) *sql.Row { return s.Read().QueryRowContext(ctx, q) }
	for name, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "10000", "query_only": "1"} {
		if got := pragma(read, name); got != want {
			t.Errorf("reader PRAGMA %s = %s, want %s", name, got, want)
		}
	}
	err = s.Write(ctx, func(tx *Tx) error {
		write := func(q string) *sql.Row { return tx.tx.QueryRowContext(ctx, q) }
		// synchronous 2 is FULL.
		for name, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "10000", "synchronous": "2", "query_only": "0"} {
			if got := pragma(write, name); got != want {
				t.Errorf("writer PRAGMA %s = %s, want %s", name, got, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read().ExecContext(ctx, "DELETE FROM principals"); err == nil {
		t.Error("the reader pool deleted rows")
	}
}

func TestStrictTablesRejectWrongTypes(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	err := s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.tx.ExecContext(t.Context(),
			"INSERT INTO versions (id, asset_id, number, created) VALUES ('v', ?, 'one', ?)", a.ID, Now())
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "cannot store TEXT value in INTEGER column") {
		t.Fatalf("inserting TEXT into versions.number: %v", err)
	}
}

func TestWritesAreSerialized(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})

	const n = 50
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			errs <- s.Write(t.Context(), func(tx *Tx) error {
				_, err := tx.AddVersion(Version{AssetID: a.ID, AuthorID: "claude-code"})
				return err
			})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	versions, err := s.Versions(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != n {
		t.Fatalf("%d versions, want %d", len(versions), n)
	}
	for i, v := range versions {
		if v.Number != n-i {
			t.Fatalf("versions[%d] is v%d, want v%d (numbers %v)", i, v.Number, n-i, numbers(versions))
		}
	}
}

func TestEmitInsideTransactionRollsBack(t *testing.T) {
	s := openTest(t)
	called := false
	s.OnCommit = func([]int64) { called = true }

	boom := errors.New("boom")
	err := s.Write(t.Context(), func(tx *Tx) error {
		if _, err := tx.Emit(Event{ActorID: "owner", Type: "test.event"}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Write = %v, want boom", err)
	}
	if n := count(t, s, "events"); n != 0 {
		t.Fatalf("%d events after a rolled-back write, want 0", n)
	}
	if called {
		t.Fatal("OnCommit was called for a rolled-back write")
	}
}

func TestOnCommitGetsTheEmittedIDs(t *testing.T) {
	s := openTest(t)
	var got [][]int64
	s.OnCommit = func(ids []int64) { got = append(got, ids) }
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	if len(got) != 0 {
		t.Fatalf("OnCommit called for a write that emitted nothing: %v", got)
	}

	var want []int64
	err := s.Write(t.Context(), func(tx *Tx) error {
		for _, typ := range []string{"version.published", "thread.created"} {
			id, err := tx.Emit(Event{ActorID: "claude-code", Type: typ, AssetID: a.ID, Payload: []byte(`{"n":1}`)})
			if err != nil {
				return err
			}
			want = append(want, id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("OnCommit got %v, want one call with %v", got, want)
	}

	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].ID != want[0] || events[1].ID != want[1] {
		t.Fatalf("events = %+v, want ids %v", events, want)
	}
	e := events[0]
	if e.Type != "version.published" || e.ActorID != "claude-code" || e.AssetID != a.ID ||
		string(e.Payload) != `{"n":1}` || len(e.At) != len("2006-01-02T15:04:05.000Z") {
		t.Fatalf("event = %+v", e)
	}
}

func TestEmitRejectsPayloadThatIsNotJSON(t *testing.T) {
	s := openTest(t)
	for _, payload := range []string{`{"n":`, `n=1`, `{'n':1}`} {
		_, err := write(t, s, func(tx *Tx) (int64, error) {
			return tx.Emit(Event{Type: "test.event", Payload: []byte(payload)})
		})
		if err == nil {
			t.Errorf("payload %s was recorded", payload)
		}
	}
	if n := count(t, s, "events"); n != 0 {
		t.Fatalf("%d events, want 0", n)
	}
	must(t, s, func(tx *Tx) (int64, error) { return tx.Emit(Event{Type: "test.event"}) })
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || string(events[0].Payload) != "{}" {
		t.Fatalf("an event without a payload = %+v, want payload {}", events)
	}
}

// TestRefusalsAreErrInvalid checks that what the store refuses as given is an
// ErrInvalid with a message of its own, never a raw SQLite error, so the API
// can answer 400; what does not exist stays an ErrNotFound.
func TestRefusalsAreErrInvalid(t *testing.T) {
	s, v := openWithVersion(t)
	draft := mustVersion(t, s, Version{AssetID: v.AssetID, Draft: true})
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	p1 := mustVersion(t, s, Version{AssetID: plan.ID})
	th := newThread(t, s, v, "owner", "root")
	mustExec(t, s, "INSERT INTO version_files (id, version_id, role, name, git_ref) VALUES (8, ?, 'text', 'plan.md', 'HEAD')", p1.ID)
	md := testBlob("# Plan", "text/markdown")
	addBlob(t, s, md)
	file := func(f File) func(tx *Tx) error {
		return func(tx *Tx) error { _, err := tx.AddFile(f); return err }
	}
	thread := func(in NewThread) func(tx *Tx) error {
		in.AuthorID = "owner"
		if in.AssetID == "" {
			in.AssetID, in.VersionID = v.AssetID, v.ID
		}
		if in.Body == "" {
			in.Body = "x"
		}
		return func(tx *Tx) error { _, err := tx.NewThread(in); return err }
	}
	for _, c := range []struct {
		name string
		fn   func(tx *Tx) error
	}{
		{"a blank thread", thread(NewThread{Body: " \n"})},
		{"a thread anchor that is not JSON", thread(NewThread{Anchor: []byte(`{"kind":`)})},
		{"a thread on a file role Spiffa does not know", thread(NewThread{FileRole: "Render front"})},
		{"a thread on another asset's version", thread(NewThread{AssetID: v.AssetID, VersionID: p1.ID})},
		{"a blank reply", func(tx *Tx) error {
			_, err := tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: ""})
			return err
		}},
		{"a blank edit", func(tx *Tx) error { _, err := tx.EditComment(th.Comments[0].ID, "owner", "\t"); return err }},
		{"a draft without a key", func(tx *Tx) error { return tx.PutDraft("owner", Draft{Body: "x"}) }},
		{"a draft anchor that is not JSON", func(tx *Tx) error { return tx.PutDraft("owner", Draft{Key: "new:x", Anchor: []byte("{"), Body: "x"}) }},
		{"a pick of another version's file", func(tx *Tx) error {
			_, err := tx.AddPick(Pick{VersionID: v.ID, FileID: 8, PickerID: "owner"})
			return err
		}},
		{"a verdict of maybe", func(tx *Tx) error {
			_, err := tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: "maybe"})
			return err
		}},
		{"a verdict on a draft", func(tx *Tx) error {
			_, err := tx.AddVerdict(Verdict{VersionID: draft.ID, ReviewerID: "owner", Value: "approved"})
			return err
		}},
		{"a link of a type Spiffa does not know", func(tx *Tx) error {
			_, err := tx.AddLink(Link{FromAsset: v.AssetID, ToAsset: plan.ID, Type: "likes"})
			return err
		}},
		{"a link from another asset's version", func(tx *Tx) error {
			_, err := tx.AddLink(Link{FromAsset: v.AssetID, FromVersion: p1.ID, ToAsset: plan.ID, Type: "related"})
			return err
		}},
		{"a link to another asset's version", func(tx *Tx) error {
			_, err := tx.AddLink(Link{FromAsset: v.AssetID, ToAsset: plan.ID, ToVersion: v.ID, Type: "related"})
			return err
		}},
		{"a bad slug", func(tx *Tx) error {
			_, err := tx.CreateAsset(Asset{Slug: "Hero 06", Kind: "model", Name: "x"})
			return err
		}},
		{"a kind Spiffa does not know", func(tx *Tx) error {
			_, err := tx.CreateAsset(Asset{Slug: "concept-1", Kind: "concept", Name: "x"})
			return err
		}},
		{"a blob hash that is not one", func(tx *Tx) error { return tx.AddBlob(files.Blob{Hash: "abc", Size: 3, MIME: "text/plain"}) }},
		{"a blob hash in capitals", func(tx *Tx) error {
			return tx.AddBlob(files.Blob{Hash: strings.ToUpper(md.Hash), Size: md.Size, MIME: md.MIME})
		}},
		{"a file of a role Spiffa does not know", file(File{VersionID: p1.ID, Role: "Plan", Name: "notes.md", Hash: md.Hash})},
		{"a file without a name", file(File{VersionID: p1.ID, Role: "text", Name: " ", Hash: md.Hash})},
		{"a file with a hash that is not one", file(File{VersionID: p1.ID, Role: "text", Name: "notes.md", Hash: "../" + md.Hash})},
		{"a file whose meta is not JSON", file(File{VersionID: p1.ID, Role: "text", Name: "notes.md", Hash: md.Hash, Meta: []byte("{")})},
		{"an asset whose meta is not JSON", func(tx *Tx) error {
			_, err := tx.CreateAsset(Asset{Slug: "concept-1", Kind: "image", Name: "x", Meta: []byte("{")})
			return err
		}},
		{"a version whose source is not JSON", func(tx *Tx) error {
			_, err := tx.AddVersion(Version{AssetID: plan.ID, Source: []byte("main")})
			return err
		}},
		{"a version whose profile is not JSON", func(tx *Tx) error {
			_, err := tx.AddVersion(Version{AssetID: plan.ID, Profile: []byte("{")})
			return err
		}},
		{"a second file of the same role and name", file(File{VersionID: p1.ID, Role: "text", Name: "plan.md", Hash: md.Hash})},
	} {
		err := s.Write(t.Context(), c.fn)
		if !errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: %v, want an ErrInvalid of the store's own", c.name, err)
		}
	}
	for table, want := range map[string]int{"assets": 2, "threads": 1, "comments": 1, "drafts": 0, "picks": 0, "reviews": 0, "links": 0, "blobs": 1, "version_files": 1} {
		if n := count(t, s, table); n != want {
			t.Errorf("%d rows in %s, want %d", n, table, want)
		}
	}

	if !errors.Is(ErrAmbiguous, ErrInvalid) {
		t.Error("ErrAmbiguous is not an ErrInvalid")
	}
	_, err := write(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: "no-such-thread", AuthorID: "owner", Body: "x"})
	})
	if !errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		t.Errorf("a reply to an unknown thread: %v, want an ErrNotFound only", err)
	}
}

func TestEventsAfterScopeAndLimit(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	b := mustAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"})
	var ids []int64
	err := s.Write(t.Context(), func(tx *Tx) error {
		for _, asset := range []string{a.ID, b.ID, a.ID, a.ID, b.ID} {
			id, err := tx.Emit(Event{Type: "test.event", AssetID: asset})
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := s.EventsAfter(t.Context(), ids[0], Scope{AssetID: a.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{ids[2], ids[3]}; !slices.Equal(eventIDs(got), want) {
		t.Fatalf("asset a after the first = %v, want %v", eventIDs(got), want)
	}
	got, err = s.EventsAfter(t.Context(), ids[0], Scope{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{ids[1], ids[2]}; !slices.Equal(eventIDs(got), want) {
		t.Fatalf("all after the first, limit 2 = %v, want %v", eventIDs(got), want)
	}
	if got[0].ActorID != "" {
		t.Fatalf("an event without an actor reads back actor %q", got[0].ActorID)
	}
	if got[0].AssetSlug != "char-07" || got[1].AssetSlug != "char-06" || got[0].VersionNumber != 0 {
		t.Fatalf("events read back as %+v, want their assets' slugs", got)
	}
	v := mustVersion(t, s, Version{AssetID: a.ID})
	err = s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.Emit(Event{Type: "test.event", AssetID: a.ID, VersionID: v.ID})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.EventsAfter(t.Context(), ids[4], Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].AssetSlug != "char-06" || got[0].VersionNumber != 1 {
		t.Fatalf("an event on v1 reads back as %+v", got)
	}
	last, err := s.LastEventID(t.Context())
	if err != nil || last != got[0].ID {
		t.Fatalf("LastEventID = %d, %v; want %d", last, err, got[0].ID)
	}
}

// A project scope keeps the events on that project's assets, and a feedback
// scope the threads, comments, verdicts and picks the owner wrote. Scope.Matches
// keeps the same events of a log read in full as EventsAfter does.
func TestEventsAfterProjectAndFeedback(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Project: "/game/.git"})
	b := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Project: "/tools/.git"})
	ids := must(t, s, func(tx *Tx) ([]int64, error) {
		var ids []int64
		for _, e := range []Event{
			{Type: "comment.created", ActorID: OwnerID, AssetID: a.ID},
			{Type: "comment.created", ActorID: "claude-code", AssetID: a.ID},
			{Type: "verdict.added", ActorID: OwnerID, AssetID: b.ID},
			{Type: "comment.edited", ActorID: OwnerID, AssetID: a.ID},
			{Type: "thread.created", ActorID: OwnerID, AssetID: a.ID},
			{Type: "pick.added", ActorID: OwnerID, AssetID: a.ID},
			{Type: "version.published", AssetID: a.ID},
			{Type: "test.event"},
		} {
			id, err := tx.Emit(e)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, nil
	})
	all, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(eventIDs(all), ids) {
		t.Fatalf("every event = %v, want %v", eventIDs(all), ids)
	}
	if e := all[0]; e.AssetProject != "/game/.git" || e.ActorKind != "owner" {
		t.Errorf("the owner's comment reads back with project %q and actor kind %q", e.AssetProject, e.ActorKind)
	}
	if all[1].ActorKind != "agent" || all[6].ActorKind != "" || all[7].AssetProject != "" {
		t.Errorf("actor kinds %q, %q and the project of an event on no asset %q", all[1].ActorKind, all[6].ActorKind, all[7].AssetProject)
	}

	pick := func(is ...int) []int64 {
		var out []int64
		for _, i := range is {
			out = append(out, ids[i])
		}
		return out
	}
	for _, c := range []struct {
		name  string
		scope Scope
		want  []int64
	}{
		{"project game", Scope{Project: "/game/.git"}, pick(0, 1, 3, 4, 5, 6)},
		{"project tools", Scope{Project: "/tools/.git"}, pick(2)},
		{"an unknown project", Scope{Project: "/nowhere/.git"}, nil},
		{"feedback", Scope{Feedback: true}, pick(0, 2, 4, 5)},
		{"feedback on char-06", Scope{AssetID: a.ID, Feedback: true}, pick(0, 4, 5)},
		{"char-06 in project tools", Scope{AssetID: a.ID, Project: "/tools/.git"}, nil},
	} {
		got, err := s.EventsAfter(t.Context(), 0, c.scope, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(eventIDs(got), c.want) {
			t.Errorf("%s: EventsAfter = %v, want %v", c.name, eventIDs(got), c.want)
		}
		var matched []int64
		for _, e := range all {
			if c.scope.Matches(e) {
				matched = append(matched, e.ID)
			}
		}
		if !slices.Equal(matched, c.want) {
			t.Errorf("%s: Matches keeps %v, want %v", c.name, matched, c.want)
		}
	}
}

func TestCursorsPerPrincipalAndSession(t *testing.T) {
	s := openTest(t)
	cursor := func(principal, session string) int64 {
		t.Helper()
		n, err := s.Cursor(t.Context(), principal, session)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	set := func(principal, session string, id int64) {
		t.Helper()
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetCursor(principal, session, id) }); err != nil {
			t.Fatal(err)
		}
	}
	if n := cursor("claude-code", "s1"); n != 0 {
		t.Fatalf("a new session's cursor = %d, want 0", n)
	}
	set("claude-code", "s1", 5)
	set("claude-code", "s2", 7)
	set("codex", "s1", 9)
	set("claude-code", "s1", 6)
	if a, b, c := cursor("claude-code", "s1"), cursor("claude-code", "s2"), cursor("codex", "s1"); a != 6 || b != 7 || c != 9 {
		t.Fatalf("cursors = %d %d %d, want 6 7 9", a, b, c)
	}
	// a writer that read the cursor before another moved it further on, such
	// as a wait that began at 5 and returns 6 after a look moved it to 9,
	// never moves it back
	set("codex", "s1", 6)
	if n := cursor("codex", "s1"); n != 9 {
		t.Fatalf("a cursor at 9 set back to 6 = %d, want 9", n)
	}
	// StartCursor starts a session's cursor, and moves none that has started
	for _, id := range []int64{3, 8} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.StartCursor("claude-code", "s3", id) }); err != nil {
			t.Fatal(err)
		}
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.StartCursor("claude-code", "s1", id) }); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := cursor("claude-code", "s3"), cursor("claude-code", "s1"); a != 3 || b != 6 {
		t.Fatalf("started cursors = %d %d, want 3 6", a, b)
	}
}

// A session holds the owner's feedback its cursor passed before the session
// saw it: Held gives it back oldest first, read as EventsAfter reads it,
// without the threads and comments on a thread that no longer awaits an
// agent; Release lets go of what it is given, and of those. Each session
// holds its own.
func TestSessionsHoldFeedback(t *testing.T) {
	s, v := openWithVersion(t)
	answered := newThread(t, s, v, OwnerID, "the brim")
	open := newThread(t, s, v, OwnerID, "the hat")
	verdict := must(t, s, func(tx *Tx) (int64, error) {
		return tx.Emit(Event{Type: "verdict.added", ActorID: OwnerID, AssetID: v.AssetID, VersionID: v.ID})
	})
	feedback, err := s.EventsAfter(t.Context(), 0, Scope{Feedback: true}, 0)
	if err != nil || len(feedback) != 3 {
		t.Fatalf("the owner's feedback = %+v, %v", feedback, err)
	}
	ids := eventIDs(feedback) // the brim, the hat, the verdict
	if ids[2] != verdict {
		t.Fatalf("feedback %v, want the verdict %d last", ids, verdict)
	}
	write := func(fn func(tx *Tx) error) {
		t.Helper()
		if err := s.Write(t.Context(), fn); err != nil {
			t.Fatal(err)
		}
	}
	held := func(principal, session string) []Event {
		t.Helper()
		got, err := s.Held(t.Context(), principal, session)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	write(func(tx *Tx) error { return tx.Hold("claude-code", "s1", []int64{ids[2], ids[0], ids[1]}) })
	write(func(tx *Tx) error { return tx.Hold("claude-code", "s1", []int64{ids[1]}) }) // twice is once
	write(func(tx *Tx) error { return tx.Hold("claude-code", "s1", nil) })
	if got := eventIDs(held("claude-code", "s1")); !slices.Equal(got, ids) {
		t.Fatalf("held %v, want %v", got, ids)
	}
	if got := held("claude-code", "s2"); len(got) != 0 {
		t.Errorf("another session holds %v", eventIDs(got))
	}
	if got := held("codex", "s1"); len(got) != 0 {
		t.Errorf("another agent's session holds %v", eventIDs(got))
	}
	e := held("claude-code", "s1")[1]
	if e.Type != "thread.created" || e.ThreadID != open.ID || e.AssetSlug != "char-06" || e.AssetProject != "/r/.git" ||
		e.VersionNumber != 1 || e.ActorKind != "owner" {
		t.Errorf("a held thread reads back as %+v", e)
	}

	// an agent answered the brim: it is news no longer
	reply(t, s, answered.ID, "claude-code", "done")
	if got := eventIDs(held("claude-code", "s1")); !slices.Equal(got, ids[1:]) {
		t.Fatalf("held after an answer %v, want %v", got, ids[1:])
	}
	// Release lets go of the hat, given, and of the brim, answered
	write(func(tx *Tx) error { return tx.Release("claude-code", "s1", []int64{ids[1]}) })
	if got := eventIDs(held("claude-code", "s1")); !slices.Equal(got, ids[2:]) {
		t.Fatalf("held after a release %v, want %v", got, ids[2:])
	}
	var rows int
	if err := s.read.QueryRowContext(t.Context(), "SELECT count(*) FROM held").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d rows held, %v; want the verdict's only", rows, err)
	}
}

// Hold keeps only what lies beyond the session's cursor as the write finds
// it: what is at or below it was given, shown or held by the mover that
// moved it there, after the caller read the cursor.
func TestHoldKeepsNothingTheStoredCursorPassed(t *testing.T) {
	s, v := openWithVersion(t)
	a := newThread(t, s, v, OwnerID, "the brim")
	b := newThread(t, s, v, OwnerID, "the hat")
	feedback, err := s.EventsAfter(t.Context(), 0, Scope{Feedback: true}, 0)
	if err != nil || len(feedback) != 2 || feedback[0].ThreadID != a.ID || feedback[1].ThreadID != b.ID {
		t.Fatalf("the owner's feedback = %+v, %v", feedback, err)
	}
	ids := eventIDs(feedback)
	// a mover of s1 moved its cursor to the brim; a late mover holds both
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.SetCursor("claude-code", "s1", ids[0]) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.Hold("claude-code", "s1", ids); err != nil {
			return err
		}
		return tx.SetCursor("claude-code", "s1", ids[1])
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Held(t.Context(), "claude-code", "s1")
	if err != nil || !slices.Equal(eventIDs(got), ids[1:]) {
		t.Fatalf("held %v, %v; want the hat %d only", eventIDs(got), err, ids[1])
	}
	// a session with no cursor yet holds all it is given
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.Hold("claude-code", "s2", ids) }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Held(t.Context(), "claude-code", "s2"); err != nil || !slices.Equal(eventIDs(got), ids) {
		t.Errorf("a new session holds %v, %v; want %v", eventIDs(got), err, ids)
	}
}

// A request for changes is news no longer once an agent answered it
// (versions_awaiting_agent): a newer version that is neither a draft nor
// withdrawn published after it, the owner's verdict on such a newer version
// after it, or an agent's comment or resolve on the asset after it. Held
// leaves it out, Answered says so and Release lets go of it. An approval is
// always news.
func TestAnsweredRequestsForChangesAreNewsNoLonger(t *testing.T) {
	s, v1 := openWithVersion(t)
	other := mustVersion(t, s, Version{AssetID: mustAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"}).ID, AuthorID: "claude-code"})
	verdict := func(v Version, value string) int64 {
		t.Helper()
		tick()
		must(t, s, func(tx *Tx) (Verdict, error) {
			return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: OwnerID, Value: value, Body: value})
		})
		id, err := s.LastEventID(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	answered := func(id int64) bool {
		t.Helper()
		got, err := s.Answered(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	held := func() []int64 {
		t.Helper()
		got, err := s.Held(t.Context(), "claude-code", "s1")
		if err != nil {
			t.Fatal(err)
		}
		return eventIDs(got)
	}
	changes, elsewhere := verdict(v1, "changes_requested"), verdict(other, "changes_requested")
	thread := newThread(t, s, other, OwnerID, "the hat")
	threadEvent, err := s.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.Hold("claude-code", "s1", []int64{changes, elsewhere}) }); err != nil {
		t.Fatal(err)
	}
	if answered(changes) || answered(elsewhere) || answered(threadEvent) {
		t.Fatal("feedback that awaits an agent is answered")
	}

	// v2 answers char-06's request; a draft would not
	tick()
	mustVersion(t, s, Version{AssetID: v1.AssetID, AuthorID: "claude-code", Draft: true})
	if answered(changes) {
		t.Fatal("a draft answered the request for changes")
	}
	mustVersion(t, s, Version{AssetID: v1.AssetID, AuthorID: "claude-code"})
	if !answered(changes) {
		t.Error("a newer version left the request for changes awaiting")
	}
	if got := held(); !slices.Equal(got, []int64{elsewhere}) {
		t.Errorf("held after v2 %v, want char-07's request %d only", got, elsewhere)
	}
	// an agent's reply on any of char-07's threads answers its request
	tick()
	reply(t, s, thread.ID, "claude-code", "smaller now")
	if !answered(elsewhere) || len(held()) != 0 {
		t.Errorf("after an agent's reply: answered %t, held %v", answered(elsewhere), held())
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.Release("claude-code", "s1", nil) }); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.read.QueryRowContext(t.Context(), "SELECT count(*) FROM held").Scan(&rows); err != nil || rows != 0 {
		t.Errorf("%d rows held after a release, %v; want none", rows, err)
	}

	// an approval is news, though no agent answers it, on a version with a newer one too
	approval := verdict(v1, "approved")
	if answered(approval) || !answered(changes) {
		t.Errorf("the approval answered %t, the request before it %t", answered(approval), answered(changes))
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.Hold("claude-code", "s1", []int64{approval}) }); err != nil {
		t.Fatal(err)
	}
	if got := held(); !slices.Equal(got, []int64{approval}) {
		t.Errorf("held %v, want the approval %d", got, approval)
	}
}

func TestSnapshotBeforeMigratingNonEmptyDB(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	snapshots := func() []string {
		t.Helper()
		names, err := filepath.Glob(filepath.Join(home, "snapshots", "spiffa-*.db"))
		if err != nil {
			t.Fatal(err)
		}
		return names
	}

	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	s.Close()
	if got := snapshots(); len(got) != 0 {
		t.Fatalf("a fresh database was snapshotted: %v", got)
	}

	// Opening again with nothing to migrate takes no snapshot.
	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := snapshots(); len(got) != 0 {
		t.Fatalf("a database with nothing to migrate was snapshotted: %v", got)
	}

	// A new migration on a database with an asset in it: one snapshot first.
	s, err = open(home, withMigration(t, "99999_later.sql",
		"-- +goose Up\nCREATE TABLE later (x INTEGER NOT NULL) STRICT;\n"))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	got := snapshots()
	if len(got) != 1 {
		t.Fatalf("snapshots = %v, want one", got)
	}

	snap, err := sql.Open("sqlite", "file:"+got[0]+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	var slug string
	if err := snap.QueryRowContext(t.Context(), "SELECT slug FROM assets").Scan(&slug); err != nil || slug != "char-06" {
		t.Fatalf("the snapshot's asset: %q, %v", slug, err)
	}
	if err := snap.QueryRowContext(t.Context(), "SELECT count(*) FROM later").Scan(new(int)); err == nil {
		t.Fatal("the snapshot was taken after the migration")
	}
}

// A home made before 00020 keeps its files, by their ids, and the picks of
// them through the rebuild of version_files, which runs with the foreign
// keys off and turns them on again.
func TestMigration00020KeepsFilesAndPicks(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00020"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID})
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	// a file and a pick of it as the code before 00020 wrote them
	model := File{ID: 1, VersionID: v.ID, Role: "model", Name: "hero.glb", Hash: glb.Hash, Size: glb.Size, MIME: glb.MIME,
		Meta: json.RawMessage(`{"tris":5000}`), Ord: 1}
	key, err := blobKey(glb.Hash)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, "INSERT INTO version_files (id, version_id, role, name, blob_hash, mime, meta, ord) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		model.ID, v.ID, model.Role, model.Name, key, model.MIME, string(model.Meta), model.Ord)
	mustExec(t, s, "INSERT INTO picks (id, version_id, file_id, picker_id, body, created) VALUES ('pick-1', ?, ?, 'owner', 'this one', ?)",
		v.ID, model.ID, Now())
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if got, err := s.Files(ctx, v.ID); err != nil || len(got) != 1 || !sameFile(got[0], model) {
		t.Errorf("the files after 00020 = %+v, %v; want %+v", got, err, model)
	}
	if picks, err := s.AssetPicks(ctx, a.ID); err != nil || len(picks) != 1 || picks[0].FileID != model.ID ||
		picks[0].FileRole != "model" || picks[0].FileName != "hero.glb" {
		t.Errorf("the picks after 00020 = %+v, %v; want the pick of file %d, model hero.glb", picks, err, model.ID)
	}
	rows, err := s.Read().QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Error("PRAGMA foreign_key_check found rows after 00020")
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	err = s.Write(ctx, func(tx *Tx) error {
		var on int
		if err := tx.tx.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
			t.Errorf("the writer's PRAGMA foreign_keys after 00020 = %d, %v; want 1", on, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var indexed bool
	if err := s.Read().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'index' AND name = 'version_files_blob' AND tbl_name = 'version_files')").Scan(&indexed); err != nil || !indexed {
		t.Errorf("version_files_blob after 00020: %t, %v", indexed, err)
	}
	snapshots, err := filepath.Glob(filepath.Join(home, "snapshots", "spiffa-*.db"))
	if err != nil || len(snapshots) != 1 {
		t.Errorf("snapshots %v, %v, want one", snapshots, err)
	}
}

// withMigration is the store's migrations plus one more.
func withMigration(t *testing.T, name, body string) fs.FS {
	t.Helper()
	m := fstest.MapFS{name: {Data: []byte(body)}}
	entries, err := fs.ReadDir(migrations, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := fs.ReadFile(migrations, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		m[e.Name()] = &fstest.MapFile{Data: data}
	}
	return m
}

func numbers(vs []Version) []int {
	out := make([]int, len(vs))
	for i, v := range vs {
		out[i] = v.Number
	}
	return out
}

func eventIDs(es []Event) []int64 {
	out := make([]int64, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

// A database that a newer Spiffa changed is left as it is, to the byte, with
// words that name that one's version; a newer Spiffa that changed nothing
// leaves it to the older one too.
func TestOpenRefusesANewerDatabase(t *testing.T) {
	home := t.TempDir()
	for _, version := range []string{"0.3.0", "0.4.1", "0.3.0", "dev", ""} {
		s, err := OpenAs(version, home, nil)
		if err != nil {
			t.Fatalf("as %q: %v", version, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	later := fstest.MapFS{"99999_later.sql": {Data: []byte("-- +goose Up\nCREATE TABLE later (id INTEGER);\n")}}
	files, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		data, err := fs.ReadFile(migrations, name)
		if err != nil {
			t.Fatal(err)
		}
		later[name] = &fstest.MapFile{Data: data}
	}
	s, err := openAs("0.10.2-dev", home, later, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(home, "spiffa.db"))
	if err != nil {
		t.Fatal(err)
	}
	want := Newer{Home: home, Made: "0.10.2", This: "0.4.1"}
	_, err = OpenAs("0.4.1", home, nil)
	if got, ok := errors.AsType[Newer](err); !ok || got != want {
		t.Errorf("opening it as 0.4.1: %v, want %+v", err, want)
	}
	if got, ok := errors.AsType[Newer](Check(t.Context(), home, "0.4.1")); !ok || got != want {
		t.Errorf("Check as 0.4.1 says %+v, want %+v", got, want)
	}
	if words := "Spiffa 0.10.2 used the reviews in " + home + ", and this older one, 0.4.1, cannot open them. Install Spiffa 0.10.2 or a later one again. Only to go back to 0.4.1: Spiffa keeps a copy of the database from before each migration in " + filepath.Join(home, "snapshots") + "; stop Spiffa and copy the one from before 0.10.2 first ran over spiffa.db, and what was done since is lost"; want.Error() != words {
		t.Errorf("it says %q, want %q", want.Error(), words)
	}
	if after, err := os.ReadFile(filepath.Join(home, "spiffa.db")); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the database changed (%v)", err)
	}
	if err := Check(t.Context(), t.TempDir(), "0.4.1"); err != nil {
		t.Errorf("Check of a home with no database: %v", err)
	}
}

// OpenAs tells that it migrates a database before it does, as that may take
// minutes, and nothing of a new one, or of one that is this version's already.
func TestOpenAsTellsOfAMigration(t *testing.T) {
	home := t.TempDir()
	old, err := open(home, migrationsBefore(t, "00020"))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what, home string
		want       int
	}{{"an older database", home, 1}, {"the same once migrated", home, 0}, {"a new one", t.TempDir(), 0}} {
		told := 0
		s, err := OpenAs("1.0.0", c.home, func() error {
			told++
			if snapshots, _ := filepath.Glob(filepath.Join(c.home, "snapshots", "*")); len(snapshots) > 0 {
				t.Errorf("%s: it was told once the migration had begun: %q", c.what, snapshots)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if told != c.want {
			t.Errorf("opening %s told of a migration %d times, want %d", c.what, told, c.want)
		}
	}
}

// Unused tells a database that nobody put anything into from any other, also
// while a server has it open, and leaves its folder as it was.
func TestUnused(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	is := func(when string, want bool) {
		t.Helper()
		if got, err := Unused(t.Context(), home); err != nil || got != want {
			t.Errorf("%s: Unused = %t, %v; want %t", when, got, err, want)
		}
	}
	is("a new one, in use by a server", true)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := filepath.Glob(filepath.Join(home, "*"))
	is("a new one", true)
	if after, _ := filepath.Glob(filepath.Join(home, "*")); !slices.Equal(after, before) {
		t.Errorf("the folder holds %q, held %q", after, before)
	}
	if s, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec("INSERT INTO devices (id, principal_id, label, cookie_hash, created) SELECT 'd', id, 'tablet', x'00', created FROM principals LIMIT 1")
	}); err != nil {
		t.Fatal(err)
	}
	is("one with a paired device, not written back yet", false)
	if unused, err := Unused(t.Context(), t.TempDir()); err == nil {
		t.Errorf("a folder with no database: %t", unused)
	}
}
