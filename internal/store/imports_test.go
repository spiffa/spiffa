package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
)

// importThread imports a thread or fails the test.
func importThread(t *testing.T, s *Store, in ImportedThread) Thread {
	t.Helper()
	return must(t, s, func(tx *Tx) (Thread, error) { return tx.ImportThread(in) })
}

// awaitingAgent lists the ids of the threads awaiting an agent, as the
// service's Inbox reads them.
func awaitingAgent(t *testing.T, s *Store) []string {
	t.Helper()
	threads, err := s.Threads(t.Context(), ThreadQuery{AwaitingAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, th := range threads {
		ids = append(ids, th.ID)
	}
	return ids
}

// assetRow is the asset list's row of slug.
func assetRow(t *testing.T, s *Store, slug string) AssetRow {
	t.Helper()
	rows, err := s.ListAssets(t.Context(), AssetFilter{Slug: slug})
	if err != nil || len(rows) != 1 {
		t.Fatalf("listing %s: %v, %v", slug, rows, err)
	}
	return rows[0]
}

const importedAt = "2026-11-11T22:09:40.449Z"

// A snapshot asked for is a copy of the database that opens as one, named
// by its time and its label; the label names a file, so it is a word.
func TestSnapshotOnDemand(t *testing.T) {
	s := openTest(t)
	mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	mustAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"})

	for label, name := range map[string]*regexp.Regexp{
		"import": regexp.MustCompile(`^spiffa-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.\d{3}Z-import\.db$`),
		"":       regexp.MustCompile(`^spiffa-\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}\.\d{3}Z\.db$`),
	} {
		path, err := s.Snapshot(t.Context(), label)
		if err != nil {
			t.Fatalf("Snapshot(%q): %v", label, err)
		}
		if filepath.Dir(path) != filepath.Join(s.home, "snapshots") || !name.MatchString(filepath.Base(path)) {
			t.Errorf("Snapshot(%q) = %s, want %s in %s", label, path, name, filepath.Join(s.home, "snapshots"))
		}
		snap, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		var assets int
		err = snap.QueryRowContext(t.Context(), "SELECT count(*) FROM assets").Scan(&assets)
		snap.Close()
		if err != nil || assets != 2 {
			t.Errorf("the snapshot %s has %d assets, %v; want 2", path, assets, err)
		}
		tick() // the next snapshot gets a name of its own
	}
	for _, label := range []string{"../x", "Import", "a b"} {
		if path, err := s.Snapshot(t.Context(), label); !errors.Is(err, ErrInvalid) {
			t.Errorf("Snapshot(%q) = %s, %v; want ErrInvalid", label, path, err)
		}
	}
}

// A quiet write records its rows and no events, so it wakes no one and
// marks no asset active; once it is loud again, an event it emits is
// recorded.
func TestQuietTxWritesNoEvents(t *testing.T) {
	s, v := openWithVersion(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	model := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "model", Name: "hero.glb", Hash: glb.Hash})
	})
	active := func() string {
		t.Helper()
		var at string
		if err := s.Read().QueryRowContext(t.Context(), "SELECT active FROM assets WHERE id = ?", v.AssetID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before, wasActive := mustLastEvent(t, s), active()
	tick()

	var thread Thread
	err := s.Write(t.Context(), func(tx *Tx) error {
		tx.Quiet(true)
		var err error
		if thread, err = tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: OwnerID, Body: "the cap"}); err != nil {
			return err
		}
		if _, err := tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: OwnerID, Value: "approved"}); err != nil {
			return err
		}
		if _, err := tx.AddPick(Pick{VersionID: v.ID, FileID: model.ID, PickerID: OwnerID, Body: "this one"}); err != nil {
			return err
		}
		if id, err := tx.Emit(Event{Type: "comment.created", ActorID: OwnerID, AssetID: v.AssetID}); id != 0 || err != nil {
			t.Errorf("a quiet Emit = %d, %v; want 0, nil", id, err)
		}
		tx.Quiet(false)
		_, err = tx.Emit(Event{Type: "import.batch", AssetID: v.AssetID, Payload: json.RawMessage(`{"threads":1,"verdicts":1,"picks":1}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if count(t, s, "threads") != 1 || count(t, s, "reviews") != 1 || count(t, s, "picks") != 1 {
		t.Errorf("the quiet write's rows: %d threads, %d verdicts, %d picks; want one each",
			count(t, s, "threads"), count(t, s, "reviews"), count(t, s, "picks"))
	}
	if !thread.AwaitingAgent {
		t.Error("a thread written quietly does not await an agent")
	}
	events, err := s.EventsAfter(t.Context(), before, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "import.batch" || events[0].ActorID != "" || events[0].AssetID != v.AssetID {
		t.Errorf("events after the write = %+v, want one import.batch without an actor", events)
	}
	if feedback, err := s.EventsAfter(t.Context(), before, Scope{Feedback: true}, 0); err != nil || len(feedback) != 0 {
		t.Errorf("feedback after the write = %+v, %v; want none", feedback, err)
	}
	if got := active(); got != wasActive {
		t.Errorf("the asset is active at %s after a quiet write, want %s", got, wasActive)
	}
}

// An imported thread is the owner's, keeps its time on the thread and its
// root comment, comes in open or resolved by no one, and awaits no agent;
// it emits nothing, and a blank one is refused.
func TestImportThreadKeepsTimesAndState(t *testing.T) {
	s, v := openWithVersion(t)
	shot := testBlob("png bytes", "image/png")
	addBlob(t, s, shot)
	before := mustLastEvent(t, s)

	anchor, data := `{"kind": "model", "pin": {"point": [0, 1, 0]}}`, `{"writtenOn": {"version": 1}}`
	open := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, FileRole: "model", Anchor: json.RawMessage(anchor),
		Data: json.RawMessage(data), Body: "the cap is too yellow", Created: importedAt,
		Attachments: []Attachment{{Hash: shot.Hash, Role: "screenshot"}}})
	if open.Created != importedAt || open.Updated != importedAt || open.CreatedBy != OwnerID || open.Status != "open" ||
		!open.Imported || open.ImportUnread || open.AwaitingAgent || open.FileRole != "model" || !jsonSame(t, open.Anchor, anchor) {
		t.Errorf("the open imported thread = %+v", open)
	}
	if len(open.Comments) != 1 {
		t.Fatalf("the open imported thread's comments = %+v, want its root", open.Comments)
	}
	root := open.Comments[0]
	want := []Attachment{{Hash: shot.Hash, MIME: "image/png", Size: shot.Size, Role: "screenshot", Meta: json.RawMessage(`{}`)}}
	if root.Created != importedAt || root.AuthorID != OwnerID || root.Body != "the cap is too yellow" || !jsonSame(t, root.Data, data) ||
		!reflect.DeepEqual(root.Attachments, want) {
		t.Errorf("the root comment = %+v", root)
	}
	var imported bool
	if err := s.Read().QueryRowContext(t.Context(), "SELECT imported FROM comments WHERE id = ?", root.ID).Scan(&imported); err != nil || !imported {
		t.Errorf("the root comment's imported = %t, %v; want true", imported, err)
	}

	const resolvedAt = "2026-11-12T08:00:00.000Z"
	resolved := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "older note", Created: importedAt, ResolvedAt: resolvedAt})
	if resolved.Status != "resolved" || resolved.ResolvedBy != "" || resolved.ResolvedAt != resolvedAt || resolved.ResolvedIn != 0 ||
		resolved.Created != importedAt || resolved.Updated != resolvedAt || resolved.Comments[0].Created != importedAt ||
		!resolved.Imported || resolved.AwaitingAgent {
		t.Errorf("the resolved imported thread = %+v", resolved)
	}

	if got := awaitingAgent(t, s); len(got) != 0 {
		t.Errorf("threads awaiting an agent = %v, want none", got)
	}
	if got := mustLastEvent(t, s); got != before {
		t.Errorf("importing threads emitted events %d…%d", before+1, got)
	}
	for _, body := range []string{"", " \n\t"} {
		if _, err := write(t, s, func(tx *Tx) (Thread, error) {
			return tx.ImportThread(ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: body, Created: importedAt})
		}); !errors.Is(err, ErrInvalid) {
			t.Errorf("importing a thread with the body %q: %v, want ErrInvalid", body, err)
		}
	}
}

// The store compares times as text, so an imported thread's times must be
// in its form (TimeFormat), and it is resolved no earlier than it was
// written.
func TestImportThreadRefusesOtherTimes(t *testing.T) {
	s, v := openWithVersion(t)
	for _, c := range []struct{ name, created, resolvedAt string }{
		{"a time in seconds", "2026-11-11T22:09:40Z", ""},
		{"a time with an offset", "2026-11-12T00:09:40.449+02:00", ""},
		{"a date", "2026-11-11", ""},
		{"a resolve time in seconds", importedAt, "2026-11-12T08:00:00Z"},
		{"a resolve before the note", importedAt, "2026-11-11T22:09:40.448Z"},
	} {
		_, err := write(t, s, func(tx *Tx) (Thread, error) {
			return tx.ImportThread(ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "the cap", Created: c.created, ResolvedAt: c.resolvedAt})
		})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("importing a thread with %s: %v, want ErrInvalid", c.name, err)
		}
	}
	if th := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "the cap", Created: importedAt, ResolvedAt: importedAt}); th.ResolvedAt != importedAt {
		t.Errorf("a thread resolved as it was written: resolved at %q, want %q", th.ResolvedAt, importedAt)
	}
}

// An unread imported thread awaits an agent, in the inbox and in the asset
// list, until an agent answers it.
func TestImportUnreadAwaitsAgent(t *testing.T) {
	s, v := openWithVersion(t)
	th := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "new note", Created: importedAt, Unread: true})
	if !th.ImportUnread || !th.AwaitingAgent {
		t.Errorf("the unread imported thread = %+v, want it unread and awaiting an agent", th)
	}
	if got := awaitingAgent(t, s); !slices.Equal(got, []string{th.ID}) {
		t.Errorf("threads awaiting an agent = %v, want %s", got, th.ID)
	}
	if row := assetRow(t, s, "char-06"); row.Awaiting != 1 {
		t.Errorf("char-06 awaits %d, want 1", row.Awaiting)
	}

	reply(t, s, th.ID, "claude-code", "On it")
	if findThread(t, s, th.ID).AwaitingAgent || len(awaitingAgent(t, s)) != 0 || assetRow(t, s, "char-06").Awaiting != 0 {
		t.Error("an unread imported thread an agent answered still awaits an agent")
	}
}

// A read imported thread awaits no agent until the owner writes in it,
// and then until an agent answers.
func TestOwnerReplyOnImportedThreadAwaitsAgent(t *testing.T) {
	s, v := openWithVersion(t)
	th := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "old note", Created: importedAt})
	if th.AwaitingAgent || len(awaitingAgent(t, s)) != 0 {
		t.Fatal("a read imported thread awaits an agent")
	}

	reply(t, s, th.ID, OwnerID, "Still too yellow")
	if !findThread(t, s, th.ID).AwaitingAgent || !slices.Equal(awaitingAgent(t, s), []string{th.ID}) {
		t.Error("the owner wrote in an imported thread, and it does not await an agent")
	}
	reply(t, s, th.ID, "claude-code", "Toned it down")
	if findThread(t, s, th.ID).AwaitingAgent || len(awaitingAgent(t, s)) != 0 {
		t.Error("an imported thread an agent answered still awaits an agent")
	}
}

// An imported latest version awaits no verdict while nothing new has
// happened on its asset since the import, as its source gave none: it
// adds nothing to what awaits the owner, so the waiting filter leaves its
// asset out, and more imported rows or an owner's reply change nothing.
// An agent's reply, a new thread or a new version after the import make it
// await the owner's verdict again, as any latest version does.
func TestWaitingLeavesOutImportedVersions(t *testing.T) {
	s := openTest(t)
	source := json.RawMessage(`{"tool": "` + ImportTool + `", "build": "b1"}`)
	imported := func(slug string) Version {
		t.Helper()
		a := mustAsset(t, s, Asset{Slug: slug, Kind: "model", Name: slug})
		return mustVersion(t, s, Version{AssetID: a.ID, Source: source, Created: importedAt})
	}
	reimported := imported("char-01")
	published := mustAsset(t, s, Asset{Slug: "char-02", Kind: "model", Name: "Hero 02"})
	mustVersion(t, s, Version{AssetID: published.ID, AuthorID: "claude-code", Source: json.RawMessage(`{"tool": "x3"}`)})
	since := imported("char-03")
	mustVersion(t, s, Version{AssetID: since.AssetID, AuthorID: "codex"})
	answered := imported("char-04")
	note := importThread(t, s, ImportedThread{AssetID: answered.AssetID, VersionID: answered.ID, Body: "the cap is too red", Created: importedAt, Unread: true})
	asked := imported("char-05")
	drafted := imported("char-06")
	ownerReplied := imported("char-07")
	oldNote := importThread(t, s, ImportedThread{AssetID: ownerReplied.AssetID, VersionID: ownerReplied.ID, Body: "the brim", Created: importedAt})

	check := func(when string, want map[string]int) {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		var waiting []string
		for _, r := range rows {
			got[r.Slug] = r.AwaitingOwner
			if r.AwaitingOwner > 0 {
				waiting = append(waiting, r.Slug)
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: awaiting the owner %v, want %v", when, got, want)
		}
		if rows, err = s.ListAssets(t.Context(), AssetFilter{Waiting: true}); err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, waiting) {
			t.Errorf("%s: waiting %v, want %v", when, got, waiting)
		}
	}
	check("after the import", map[string]int{"char-01": 0, "char-02": 1, "char-03": 1, "char-04": 0, "char-05": 0, "char-06": 0, "char-07": 0})

	importThread(t, s, ImportedThread{AssetID: reimported.AssetID, VersionID: reimported.ID, Body: "a note from a later import", Created: importedAt})
	mustVersion(t, s, Version{AssetID: reimported.AssetID, Source: source, Withdrawn: importedAt})
	reply(t, s, oldNote.ID, OwnerID, "still too wide")
	check("after more imported rows and an owner's reply", map[string]int{"char-01": 0, "char-02": 1, "char-03": 1, "char-04": 0, "char-05": 0, "char-06": 0, "char-07": 0})

	reply(t, s, note.ID, "claude-code", "toned it down in the next build")
	newThread(t, s, asked, OwnerID, "the shoes are too big")
	mustVersion(t, s, Version{AssetID: drafted.AssetID, AuthorID: "claude-code", Draft: true})
	check("after an agent's reply, a new thread and a new draft", map[string]int{"char-01": 0, "char-02": 1, "char-03": 1, "char-04": 2, "char-05": 1, "char-06": 1, "char-07": 0})
}

// Open imported threads count among an asset's open threads, as any other.
func TestImportedThreadsCountAsOpen(t *testing.T) {
	s, v := openWithVersion(t)
	open := importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "open note", Created: importedAt})
	importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "resolved note", Created: importedAt, ResolvedAt: importedAt})
	importThread(t, s, ImportedThread{AssetID: v.AssetID, VersionID: v.ID, Body: "unread note", Created: importedAt, Unread: true})
	if row := assetRow(t, s, "char-06"); row.Open != 2 {
		t.Errorf("char-06 counts %d open threads, want its 2 open imported ones", row.Open)
	}

	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(open.ID, OwnerID, true, 0) })
	if row := assetRow(t, s, "char-06"); row.Open != 1 {
		t.Errorf("char-06 counts %d open threads after one was resolved, want 1", row.Open)
	}
}

// MarkActive moves an asset's active time on, never back.
func TestMarkActiveKeepsMax(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Created: "2026-12-01T10:00:00.000Z"})
	active := func() string {
		t.Helper()
		var at string
		if err := s.Read().QueryRowContext(t.Context(), "SELECT active FROM assets WHERE id = ?", a.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, c := range []struct{ at, want string }{
		{"2026-12-03T10:00:00.000Z", "2026-12-03T10:00:00.000Z"},
		{"2026-12-02T10:00:00.000Z", "2026-12-03T10:00:00.000Z"},
		{"2026-12-04T10:00:00.000Z", "2026-12-04T10:00:00.000Z"},
	} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.MarkActive(a.ID, c.at) }); err != nil {
			t.Fatal(err)
		}
		if got := active(); got != c.want {
			t.Errorf("active after MarkActive(%s) = %s, want %s", c.at, got, c.want)
		}
	}
}

// A home made before 00021 keeps its threads, comments and import keys:
// a thread is not unread and still awaits an agent, and a key has no hash.
func TestMigration00021KeepsRows(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00021"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID})
	// a thread as the code before 00021 wrote it
	mustExec(t, s, "INSERT INTO threads (id, asset_id, version_id, created_by, created, updated) VALUES ('thread-1', ?, ?, 'owner', ?, ?)",
		a.ID, v.ID, importedAt, importedAt)
	mustExec(t, s, "INSERT INTO comments (id, thread_id, author_id, body, created) VALUES ('comment-1', 'thread-1', 'owner', 'the cap', ?)", importedAt)
	mustExec(t, s, "INSERT INTO imports (source, key, target_id, created) VALUES ('threads', 'k1', 'thread-1', ?)", importedAt)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := findThread(t, s, "thread-1"); got.ImportUnread || got.Imported || !got.AwaitingAgent || len(got.Comments) != 1 {
		t.Errorf("the thread after 00021 = %+v, want it awaiting an agent as before", got)
	}
	var target, hash string
	if err := s.read.QueryRowContext(t.Context(), "SELECT target_id, hash FROM imports WHERE source = 'threads' AND key = 'k1'").Scan(&target, &hash); err != nil ||
		target != "thread-1" || hash != "" {
		t.Errorf("the import key after 00021 = %q, %q, %v; want thread-1 with no hash", target, hash, err)
	}
}
