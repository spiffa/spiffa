package service_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// noAsk is the refusal of a decision write that answers no ask.
const noAsk = "a decision answers the owner's Make a decision: name its thread in from"

// decisionAsset is a service with char-06 bound to its entry and published
// from a branch's checkout, which it gives, and extra entries in the file.
func decisionAsset(t *testing.T, extra ...assetsfile.Entry) (*service.Service, *gittest.Repo) {
	t.Helper()
	svc, _ := newService(t)
	main, project := committedAssets(t, svc, append([]assetsfile.Entry{entry(idFig06, "char-06", "wip", 0)}, extra...)...)
	r := main.Checkout(worktree(t, main, "-b", "feat/hero"))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	return svc, r
}

// askDecision is a thread the owner starts on the asset with body, and asks to
// make a decision of.
func askDecision(t *testing.T, svc *service.Service, slug, body string) api.Thread {
	t.Helper()
	th := newThread(t, svc, owner, slug, body)
	if _, err := svc.AskDecision(t.Context(), owner, th.ID, "", "", service.SentDraft{}); err != nil {
		t.Fatal(err)
	}
	return th
}

func writeDecision(t *testing.T, svc *service.Service, in service.DecisionInput) api.DecisionWrite {
	t.Helper()
	w, err := svc.WriteDecision(t.Context(), agent, "", in)
	if err != nil {
		t.Fatalf("writing the decision %+v: %v", in, err)
	}
	return w
}

func thread(t *testing.T, svc *service.Service, id string) api.Thread {
	t.Helper()
	th, err := svc.Thread(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// Make a decision is the owner's comment that awaits an agent.
func TestMakeADecisionAwaitsAnAgent(t *testing.T) {
	svc, _ := decisionAsset(t)
	th := newThread(t, svc, owner, "char-06", "the brim")
	reply(t, svc, agent, th.ID, "4 cm?")

	if _, err := svc.AskDecision(t.Context(), agent, th.ID, "", "", service.SentDraft{}); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("an agent asking for a decision: %v, want forbidden", err)
	}
	c, err := svc.AskDecision(t.Context(), owner, th.ID, "", "", service.SentDraft{})
	if err != nil || c.Body != "Make a decision." {
		t.Fatalf("AskDecision = %+v, %v; want the body Make a decision.", c, err)
	}
	got := thread(t, svc, th.ID)
	last := got.Comments[len(got.Comments)-1]
	var data struct{ Decide bool }
	if err := json.Unmarshal(last.Data, &data); err != nil || !data.Decide || !got.AwaitingAgent {
		t.Errorf("the thread awaits an agent %t, its last comment's data %s; want awaiting with decide true", got.AwaitingAgent, last.Data)
	}
}

// A decision is written only in answer to a pending ask, and once.
func TestWriteDecisionNeedsAPendingAsk(t *testing.T) {
	svc, _ := decisionAsset(t)
	th := newThread(t, svc, owner, "char-06", "the brim")
	in := service.DecisionInput{Asset: "char-06", Text: "Keep the hat brim at 4 cm", From: []string{th.ID}}
	if _, err := svc.WriteDecision(t.Context(), agent, "", in); err == nil || err.Error() != noAsk {
		t.Fatalf("a write with no ask: %v, want %q", err, noAsk)
	}
	if _, err := svc.AskDecision(t.Context(), owner, th.ID, "", "", service.SentDraft{}); err != nil {
		t.Fatal(err)
	}
	writeDecision(t, svc, in)
	if _, err := svc.WriteDecision(t.Context(), agent, "", in); err == nil || err.Error() != noAsk {
		t.Errorf("a second write on the answered thread: %v, want %q", err, noAsk)
	}
}

// The decision goes to the asset's entry, and the thread is answered.
func TestWriteDecisionAnswersTheThread(t *testing.T) {
	svc, r := decisionAsset(t)
	th := askDecision(t, svc, "char-06", "the brim")

	w := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "  Keep the hat brim at 4 cm\n", From: []string{th.ID[:8]}})
	if w.Write.Message != updated(r.Dir) {
		t.Errorf("the write = %+v, want %q", w.Write, updated(r.Dir))
	}
	e, _ := parsed(t, r.Dir).ByID(idFig06)
	if len(e.Decisions) != 1 {
		t.Fatalf("the entry's decisions = %+v, want one", e.Decisions)
	}
	d := e.Decisions[0]
	id, err := uuid.Parse(d.ID)
	if err != nil || id[6]>>4 != 7 || d.ID != w.Decision.ID {
		t.Errorf("the decision's id %q (%v), want a UUID v7 and the answer's %q", d.ID, err, w.Decision.ID)
	}
	if d.Text != "Keep the hat brim at 4 cm" || !reflect.DeepEqual(d.From, []string{th.ID}) || d.At == "" ||
		d.By != (assetsfile.DecisionBy{Asked: "owner", Agent: "claude-code"}) {
		t.Errorf("the decision = %+v", d)
	}
	got := thread(t, svc, th.ID)
	last := got.Comments[len(got.Comments)-1]
	if last.Body != "Decision written: Keep the hat brim at 4 cm" || last.AuthorKind != "agent" || got.AwaitingAgent {
		t.Errorf("the thread's last comment %q by %s, awaiting %t; want the agent's answer", last.Body, last.AuthorKind, got.AwaitingAgent)
	}
	var data struct{ Decision string }
	if err := json.Unmarshal(last.Data, &data); err != nil || data.Decision != d.ID {
		t.Errorf("the answer's data = %s, want the decision's id", last.Data)
	}
}

// A text that is empty, too long or more than one paragraph is refused.
func TestWriteDecisionChecksItsText(t *testing.T) {
	svc, _ := decisionAsset(t)
	th := askDecision(t, svc, "char-06", "the brim")
	for _, text := range []string{" ", strings.Repeat("x", 281), "One.\n\nTwo."} {
		_, err := svc.WriteDecision(t.Context(), agent, "", service.DecisionInput{Asset: "char-06", Text: text, From: []string{th.ID}})
		if err == nil {
			t.Errorf("the text %q was written", text)
		}
	}
	writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: strings.Repeat("ä", 280), From: []string{th.ID}})
}

// An update with a retire replaces the decisions member alone.
func TestUpdateAndRetireInOneWrite(t *testing.T) {
	svc, r := decisionAsset(t)
	first := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "Brim 4 cm", From: []string{askDecision(t, svc, "char-06", "brim").ID}})
	second := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "Brim is straw", From: []string{askDecision(t, svc, "char-06", "straw").ID}})
	th := askDecision(t, svc, "char-06", "both")
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	w := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", ID: first.Decision.ID, Text: "Straw brim, 4 cm", From: []string{th.ID},
		Retire: []string{second.Decision.ID}})
	if !reflect.DeepEqual(w.Retired, []string{second.Decision.ID}) {
		t.Errorf("retired %v, want %s", w.Retired, second.Decision.ID)
	}
	after := readFile(t, filepath.Join(r.Dir, "assets.json"))
	e, _ := parsed(t, r.Dir).ByID(idFig06)
	if len(e.Decisions) != 1 {
		t.Fatalf("the decisions = %+v, want one", e.Decisions)
	}
	d := e.Decisions[0]
	if d.ID != first.Decision.ID || d.Text != "Straw brim, 4 cm" || d.At != first.Decision.At || d.Updated == "" {
		t.Errorf("the decision = %+v, want the first updated, at %s", d, first.Decision.At)
	}
	if want, err := assetsfile.Apply([]byte(before), assetsfile.SetMembers{ID: idFig06,
		Members: []assetsfile.Member{{Name: "decisions", Value: e.Decisions}}}); err != nil || string(want) != after {
		t.Errorf("the write changed more than the decisions member (%v):\n%s", err, after)
	}
	got := thread(t, svc, th.ID)
	if last := got.Comments[len(got.Comments)-1]; last.Body != "Decision updated: Straw brim, 4 cm" {
		t.Errorf("the answer = %q", last.Body)
	}
}

// A decision refers to reference entries only.
func TestDecisionRefsMustBeReferenceEntries(t *testing.T) {
	ref := assetsfile.Entry{ID: idSpruce, Name: "char-06-ref-1", Kind: "image", Use: "reference", Status: "accepted", Version: 1}
	svc, r := decisionAsset(t, entry(idHero07, "char-07", "wip", 0), ref)
	th := askDecision(t, svc, "char-06", "the brim")

	in := service.DecisionInput{Asset: "char-06", Text: "Brim as in the picture", From: []string{th.ID}, Refs: []string{idHero07}}
	if _, err := svc.WriteDecision(t.Context(), agent, "", in); err == nil || !strings.Contains(err.Error(), idHero07) {
		t.Fatalf("a ref to a game entry: %v, want a refusal naming it", err)
	}
	in.Refs = []string{idSpruce}
	writeDecision(t, svc, in)
	if e, _ := parsed(t, r.Dir).ByID(idFig06); len(e.Decisions) != 1 || !reflect.DeepEqual(e.Decisions[0].Refs, []string{idSpruce}) {
		t.Errorf("the decisions = %+v, want one with the reference", e.Decisions)
	}
}

// The owner deletes a decision at any time, which is feedback; an agent
// only in answer to an ask.
func TestOwnerDeletesADecision(t *testing.T) {
	svc, r := writesFeedback(t)
	d := writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "Brim 4 cm", From: []string{askDecision(t, svc, "char-06", "brim").ID}})
	wait(t, svc, service.WaitInput{Session: "s"}, false) // the ask is answered, the write is the agent's

	if _, err := svc.DeleteDecision(t.Context(), agent, "", "char-06", d.Decision.ID, ""); err == nil || err.Error() != noAsk {
		t.Fatalf("an agent deleting with no ask: %v, want %q", err, noAsk)
	}
	w, err := svc.DeleteDecision(t.Context(), owner, "", "char-06", d.Decision.ID, "")
	if err != nil || w.Message != updated(r.Dir) {
		t.Fatalf("the owner's delete = %+v, %v", w, err)
	}
	if e, _ := parsed(t, r.Dir).ByID(idFig06); len(e.Decisions) != 0 {
		t.Errorf("the decisions = %+v, want none", e.Decisions)
	}
	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Event.Type != "assets.written" || f.AssetsFile == nil || f.AssetsFile.Message != updated(r.Dir) {
		t.Errorf("the feedback = %+v, want the owner's assets.written", f)
	}
	log, err := svc.Decisions(t.Context(), "", "char-06")
	if err != nil || log.Folder != r.Dir || len(log.Decisions) != 0 {
		t.Errorf("Decisions = %+v, %v; want none in %s", log, err, r.Dir)
	}
}

// What the owner wrote in a thread never reaches the file.
func TestConversationsNeverReachTheFile(t *testing.T) {
	svc, r := decisionAsset(t)
	th := askDecision(t, svc, "char-06", "secret wording 123")
	writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "Brim 4 cm", From: []string{th.ID}})
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); strings.Contains(got, "secret wording 123") || strings.Contains(got, "Make a decision") {
		t.Errorf("the file holds the conversation:\n%s", got)
	}
}

// An asset with no entry gets one, a wip at version 0, with the decision.
func TestDecisionOnAnAssetWithNoEntry(t *testing.T) {
	svc, r := decisionAsset(t)
	publishModel(t, svc, "char-08", r.Dir, "glTF hero 8")
	th := askDecision(t, svc, "char-08", "the brim")

	writeDecision(t, svc, service.DecisionInput{Asset: "char-08", Text: "Brim 4 cm", From: []string{th.ID}})
	e, ok := parsed(t, r.Dir).ByName("char-08")
	if !ok || e.Status != "wip" || e.Version != 0 || e.Use != "game" || len(e.Decisions) != 1 || e.Decisions[0].Text != "Brim 4 cm" {
		t.Fatalf("the entry = %+v, %t; want a wip at 0 with the decision", e, ok)
	}
	if got := getAsset(t, svc, "char-08"); got.Entry != nil || len(got.Elsewhere) != 1 || got.Elsewhere[0].Folder != r.Dir {
		t.Errorf("char-08's entry = %+v elsewhere %+v, want none in main and the branch's in %s", got.Entry, got.Elsewhere, r.Dir)
	}
}

// A decision's new entry in a branch's file takes the main folder's name
// for the asset's id.
func TestDecisionAddsTheMainFilesNameOnABranch(t *testing.T) {
	svc, _ := newService(t)
	wt, id := strippedOnBranch(t, svc)
	th := askDecision(t, svc, "old-chair", "the legs")

	writeDecision(t, svc, service.DecisionInput{Asset: "old-chair", Text: "Four legs", From: []string{th.ID}})
	if e, ok := parsed(t, wt).ByID(id); !ok || e.Name != "chair" || len(e.Decisions) != 1 {
		t.Errorf("the branch's entry = %+v (%t), want chair with the decision", e, ok)
	}
}

// An asset in a project Spiffa has no row of (imported, or published before
// projects were kept) has an empty decision log to read; a change to it
// is refused.
func TestDecisionsOfAnAssetInNoKnownProject(t *testing.T) {
	svc, st := newService(t)
	folder := t.TempDir()
	if err := st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.CreateAsset(store.Asset{Slug: "old-hero", Kind: "image", Name: "old hero", Project: folder})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	log, err := svc.Decisions(t.Context(), "", "old-hero")
	if err != nil {
		t.Fatalf("reading old-hero's decisions: %v", err)
	}
	if log.Decisions == nil || len(log.Decisions) != 0 {
		t.Errorf("old-hero's decisions = %#v, want an empty list", log.Decisions)
	}
	_, err = svc.DeleteDecision(t.Context(), owner, "", "old-hero", "abcd", "")
	if err == nil || !strings.Contains(err.Error(), "in no project Spiffa knows") {
		t.Errorf("deleting a decision of old-hero: %v, want it refused as in no project Spiffa knows", err)
	}
}
