package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/store"
)

// maxDecisionText is the most characters a decision's text has.
const maxDecisionText = 280

// errNoAsk refuses a decision written or deleted by an agent that answers
// no pending ask (pendingAsks).
var errNoAsk = kindError{"a decision answers the owner's Make a decision: name its thread in from", store.ErrConflict}

// blankLine is a blank line, which ends a paragraph.
var blankLine = regexp.MustCompile(`\n[ \t\r]*\n`)

// AskDecision is the owner's Make a decision on a thread: a comment of
// line ("Make a decision." when blank) with the data {"decide": true}, so
// the thread awaits an agent to write the decision (WriteDecision). draft is
// the one the line was written in, which goes with it.
func (s *Service) AskDecision(ctx context.Context, who Who, threadID, line, clientID string, draft SentDraft) (api.Comment, error) {
	if err := ownerOnly(who, "ask for a decision"); err != nil {
		return api.Comment{}, err
	}
	th, err := s.st.FindThread(ctx, threadID)
	if err != nil {
		return api.Comment{}, err
	}
	asset, err := s.assetByID(ctx, th.AssetID)
	if err != nil {
		return api.Comment{}, err
	}
	if err := decidable(asset); err != nil {
		return api.Comment{}, err
	}
	if strings.TrimSpace(line) == "" {
		line = "Make a decision."
	}
	return s.Reply(ctx, who, th.ID, ReplyInput{Body: line, ClientID: clientID, Data: json.RawMessage(`{"decide": true}`), Draft: draft})
}

// DecisionInput is an agent's decision on an asset: a new one, or with ID
// (or a unique prefix of it of 4 or more characters) an update of one;
// its Text, the threads it answers (From), the reference entries it rests
// on (Refs), and the decisions it replaces (Retire). Session is the
// agent's session, which starts its cursor here when it never looked.
type DecisionInput struct {
	Asset   string   `json:"asset"`
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	From    []string `json:"from"`
	Refs    []string `json:"refs"`
	Retire  []string `json:"retire"`
	Session string   `json:"session"`
}

// WriteDecision writes an agent's decision into the asset's entry in its
// project's assets.json (writeTarget of its latest version), in answer to
// the owner's Make a decision on one of the From threads at least. One
// edit replaces the entry's decisions: the new or updated one, without
// those retired; an asset with no entry there gets one first, a wip at
// version 0. An update keeps the decision's at, sets its updated, and adds
// the new threads and refs to its own. Each From thread then gets the
// agent's answer "Decision written: <text>" (or "Decision updated: …"),
// so it no longer awaits an agent. The write is an assets.written of the
// agent's, which is not feedback.
func (s *Service) WriteDecision(ctx context.Context, who Who, project string, in DecisionInput) (api.DecisionWrite, error) {
	if who.Principal.Kind != "agent" {
		return api.DecisionWrite{}, forbiddenf("only an agent writes a decision, in answer to the owner's Make a decision")
	}
	text, err := decisionText(in.Text)
	if err != nil {
		return api.DecisionWrite{}, err
	}
	asset, err := s.decisionAsset(ctx, project, in.Asset)
	if err != nil {
		return api.DecisionWrite{}, err
	}
	from, err := s.pendingAsks(ctx, asset, in.From)
	if err != nil {
		return api.DecisionWrite{}, err
	}
	p, folder, f, unlock, err := s.decisionFile(ctx, asset)
	if err != nil {
		return api.DecisionWrite{}, err
	}
	defer unlock()
	for _, ref := range in.Refs {
		if e, ok := f.ByID(ref); !ok || e.Use != "reference" {
			return api.DecisionWrite{}, invalidf("ref %s is not a reference entry of %s in %s", ref, p.AssetsPath, folder)
		}
	}
	e, found := entryOf(f, asset)
	decisions := slices.Clone(e.Decisions)
	by := assetsfile.DecisionBy{Asked: "owner", Agent: who.Principal.ID}
	var d assetsfile.Decision
	answer := "Decision written: "
	if in.ID != "" {
		i, err := findDecision(decisions, in.ID, asset.Slug)
		if err != nil {
			return api.DecisionWrite{}, err
		}
		d = decisions[i]
		d.Text, d.From, d.Refs, d.By, d.Updated = text, union(d.From, from), union(d.Refs, in.Refs), by, store.Now()
		decisions[i] = d
		answer = "Decision updated: "
	} else {
		d = assetsfile.Decision{ID: uuid.NewV7().String(), Text: text, From: from, Refs: union(nil, in.Refs), By: by, At: store.Now()}
		decisions = append(decisions, d)
	}
	retired := []string{}
	for _, id := range in.Retire {
		i, err := findDecision(decisions, id, asset.Slug)
		if err != nil {
			return api.DecisionWrite{}, err
		}
		if decisions[i].ID == d.ID {
			return api.DecisionWrite{}, invalidf("decision %s cannot retire itself", d.ID[:8])
		}
		retired = append(retired, decisions[i].ID)
		decisions = slices.Delete(decisions, i, i+1)
	}

	var edits []assetsfile.Edit
	entryID, bind := asset.EntryID, false
	if !found {
		if entryID == "" {
			entryID, bind = uuid.NewV7().String(), true
		}
		edits = append(edits, assetsfile.AddEntry{Entry: assetsfile.Entry{ID: entryID, Name: s.newEntryName(ctx, p, folder, asset), Kind: asset.Kind,
			Use: useFor(p.UseRules, asset.Slug), Status: "wip", Version: 0}})
	}
	edits = append(edits, setDecisions(entryID, decisions))
	w, err := s.editLocked(ctx, p, folder, act{who: who, why: "decision"}, edits...)
	if err != nil {
		return api.DecisionWrite{Write: w}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if bind {
			if err := tx.BindEntry(asset.ID, entryID); err != nil {
				return err
			}
		}
		id, err := answerDecision(tx, who, asset, w, from, answer+text, d.ID)
		if err != nil {
			return err
		}
		return tx.StartCursor(who.Principal.ID, cmp.Or(in.Session, defaultSession), id)
	})
	return api.DecisionWrite{Decision: apiDecision(d), Retired: retired, Write: w}, err
}

// Decisions is the asset's decision log in the assets.json of the checkout
// an act on it writes (writeTarget of its latest version): none when the
// file or the asset's entry is not there, or the asset is in a project
// Spiffa has no row of (imported, or published before projects were kept).
func (s *Service) Decisions(ctx context.Context, project, slug string) (api.DecisionLog, error) {
	asset, err := s.decisionAsset(ctx, project, slug)
	if err != nil {
		return api.DecisionLog{}, err
	}
	if _, err := s.st.Project(ctx, asset.Project); errors.Is(err, store.ErrNotFound) {
		return api.DecisionLog{Decisions: []api.Decision{}}, nil
	}
	p, folder, err := s.assetTarget(ctx, asset)
	if err != nil {
		return api.DecisionLog{}, err
	}
	out := api.DecisionLog{Folder: folder, Decisions: []api.Decision{}}
	_, f, err := s.readAssets(ctx, p, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, kindError{fmt.Sprintf("%s in %s cannot be read: %v", p.AssetsPath, folder, err), store.ErrConflict}
	}
	e, _ := entryOf(f, asset)
	for _, d := range e.Decisions {
		out.Decisions = append(out.Decisions, apiDecision(d))
	}
	return out, nil
}

// DeleteDecision removes the decision id (or a unique prefix of it of 4
// or more characters) from the asset's entry. The owner deletes any at any
// time, and the write is feedback; an agent only in answer to the owner's
// Make a decision on the thread forThread, which then gets the agent's
// answer "Decision deleted: <text>".
func (s *Service) DeleteDecision(ctx context.Context, who Who, project, slug, id, forThread string) (api.AssetsWrite, error) {
	if !who.IsOwner() && who.Principal.Kind != "agent" {
		return api.AssetsWrite{}, forbiddenf("only the owner or an agent deletes a decision")
	}
	asset, err := s.decisionAsset(ctx, project, slug)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	var answered []string
	if !who.IsOwner() {
		if answered, err = s.pendingAsks(ctx, asset, []string{forThread}); err != nil {
			return api.AssetsWrite{}, err
		}
	}
	p, folder, f, unlock, err := s.decisionFile(ctx, asset)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	defer unlock()
	e, found := entryOf(f, asset)
	if !found {
		return api.AssetsWrite{}, notFoundf("no decision %s on %s", id, slug)
	}
	i, err := findDecision(e.Decisions, id, slug)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	d := e.Decisions[i]
	w, err := s.editLocked(ctx, p, folder, act{who: who, why: "decision"}, setDecisions(e.ID, slices.Delete(slices.Clone(e.Decisions), i, i+1)))
	if err != nil {
		return w, err
	}
	return w, s.st.Write(ctx, func(tx *store.Tx) error {
		_, err := answerDecision(tx, who, asset, w, answered, "Decision deleted: "+d.Text, d.ID)
		return err
	})
}

// decisionText is a decision's text trimmed: 1 to maxDecisionText
// characters in one paragraph.
func decisionText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n == 0 || n > maxDecisionText {
		return "", invalidf("text: give 1 to %d characters, not %d", maxDecisionText, n)
	}
	if blankLine.MatchString(text) {
		return "", invalidf("text: give one paragraph, with no blank line")
	}
	return text, nil
}

// decisionAsset is the asset slug in the project ref names, which must be
// one Spiffa writes the entry of (writable).
func (s *Service) decisionAsset(ctx context.Context, project, slug string) (store.Asset, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return store.Asset{}, err
	}
	return asset, decidable(asset)
}

// decidable refuses an asset Spiffa does not write the entry of (writable),
// which has no decisions.
func decidable(asset store.Asset) error {
	if !writable(asset) {
		return invalidf("%s is a part, a code review or in no project: decisions are on whole assets of a project", asset.Slug)
	}
	return nil
}

// decisionFile is the asset's project, the checkout an act on it writes,
// and that checkout's assets.json, which must be there and readable, read
// under the file's lock (lockAssetsFile), which the caller releases with
// unlock once it has written; on an error it is released already.
func (s *Service) decisionFile(ctx context.Context, asset store.Asset) (store.Project, string, *assetsfile.File, func(), error) {
	p, folder, err := s.assetTarget(ctx, asset)
	if err != nil {
		return p, folder, nil, nil, err
	}
	unlock := s.lockAssetsFile(p, folder)
	_, f, err := s.readAssets(ctx, p, folder)
	if err != nil {
		unlock()
		_, err = notWritten(p, assetsWrite(p, folder), err)
		return p, folder, nil, nil, err
	}
	return p, folder, f, unlock, nil
}

// pendingAsks gives the full ids of the threads ids names (blank ones
// skipped), which must all be on the asset, and at least one of them a
// pending ask: a thread that awaits an agent and whose newest comment,
// the owner's, has the data decide: true.
func (s *Service) pendingAsks(ctx context.Context, asset store.Asset, ids []string) ([]string, error) {
	var out []string
	pending := false
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		th, err := s.st.FindThread(ctx, strings.TrimSpace(id))
		if err != nil {
			return nil, err
		}
		if th.AssetID != asset.ID {
			return nil, invalidf("thread %s is not on %s", th.ID[:8], asset.Slug)
		}
		pending = pending || asksForDecision(th)
		if !slices.Contains(out, th.ID) {
			out = append(out, th.ID)
		}
	}
	if !pending {
		return nil, errNoAsk
	}
	return out, nil
}

// asksForDecision tells whether the thread awaits an agent's decision.
func asksForDecision(th store.Thread) bool {
	if !th.AwaitingAgent || len(th.Comments) == 0 {
		return false
	}
	var data struct {
		Decide bool `json:"decide"`
	}
	return json.Unmarshal(th.Comments[len(th.Comments)-1].Data, &data) == nil && data.Decide
}

// answerDecision answers each of the threads with the agent's comment
// body, its data {"decision": id}, and records the assets.written of the
// write w; it gives the event's id.
func answerDecision(tx *store.Tx, who Who, asset store.Asset, w api.AssetsWrite, threads []string, body, id string) (int64, error) {
	data, err := json.Marshal(map[string]string{"decision": id})
	if err != nil {
		return 0, err
	}
	for _, th := range threads {
		if _, err := tx.Reply(store.NewReply{ThreadID: th, AuthorID: who.Principal.ID, DeviceID: who.DeviceID, Body: body, Data: data}); err != nil {
			return 0, err
		}
	}
	return emitWritten(tx, who, asset.ID, w, "decision")
}

// entryOf is the asset's entry in f, by the id the asset carries.
func entryOf(f *assetsfile.File, asset store.Asset) (assetsfile.Entry, bool) {
	if asset.EntryID == "" {
		return assetsfile.Entry{}, false
	}
	return f.ByID(asset.EntryID)
}

// setDecisions is the edit that makes the entry's decisions the list.
func setDecisions(entryID string, decisions []assetsfile.Decision) assetsfile.Edit {
	if decisions == nil {
		decisions = []assetsfile.Decision{}
	}
	return assetsfile.SetMembers{ID: entryID, Members: []assetsfile.Member{{Name: "decisions", Value: decisions}}}
}

// findDecision is the index of the decision id, or of the one decision
// whose id starts with it when it has 4 or more characters.
func findDecision(decisions []assetsfile.Decision, id, slug string) (int, error) {
	found := -1
	for i, d := range decisions {
		switch {
		case d.ID == id:
			return i, nil
		case len(id) >= 4 && strings.HasPrefix(d.ID, id):
			if found >= 0 {
				return -1, invalidf("%s names more than one decision of %s: give more of its id", id, slug)
			}
			found = i
		}
	}
	if found < 0 {
		return -1, notFoundf("no decision %s on %s", id, slug)
	}
	return found, nil
}

// union is a with the items of b it lacks added, in order; never nil.
func union(a, b []string) []string {
	out := append([]string{}, a...)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// DecisionLine is a decision as list_decisions and spiffa decision list put
// it: "<id>  <text>  (from <thread8>…, …; refs <n>)".
func DecisionLine(d api.Decision) string {
	from := make([]string, len(d.From))
	for i, th := range d.From {
		from[i] = th[:min(8, len(th))] + "…"
	}
	if len(from) == 0 {
		return fmt.Sprintf("%s  %s  (refs %d)", d.ID, d.Text, len(d.Refs))
	}
	return fmt.Sprintf("%s  %s  (from %s; refs %d)", d.ID, d.Text, strings.Join(from, ", "), len(d.Refs))
}

// DecisionWritten is the answer to a decision written on the asset:
// "Decision <id8> written on <asset>." and the write's message.
func DecisionWritten(asset string, w api.DecisionWrite) string {
	return fmt.Sprintf("Decision %s written on %s.\n%s", w.Decision.ID[:8], asset, w.Write.Message)
}
