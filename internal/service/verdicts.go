package service

import (
	"context"
	"encoding/json"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// VerdictInput is a verdict as AddVerdict records it.
type VerdictInput struct {
	Value string `json:"value"` // approved, changes_requested or declined
	Body  string `json:"body"`  // the summary
	// ClientID is the page's id for the verdict, so a retried request finds
	// the verdict the first recorded rather than recording a second.
	ClientID string `json:"clientId"`
}

// AddVerdict records the owner's verdict on version n of an asset. A
// verdict that asks for changes awaits an agent's answer; a decline ("no,
// don't use it, and don't iterate on it") awaits none, and writes nothing
// to assets.json. An approval is
// then written to the project's assets.json (accept), and its
// verdict.added event, recorded after the write, carries the write
// ({"assetsFile"}), or why it failed; a failed write keeps the verdict. A
// retried verdict (its ClientID recorded) writes nothing again.
func (s *Service) AddVerdict(ctx context.Context, who Who, project, slug string, n int, in VerdictInput) (api.Verdict, error) {
	if err := ownerOnly(who, "give a verdict"); err != nil {
		return api.Verdict{}, err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Verdict{}, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.Verdict{}, err
	}
	accepting := in.Value == "approved" && writable(asset)
	var r store.Verdict
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		retried, err := tx.VerdictByClientID(in.ClientID)
		if err != nil {
			return err
		}
		accepting = accepting && retried == ""
		tx.Quiet(accepting) // its event follows the write
		r, err = tx.AddVerdict(store.Verdict{VersionID: v.ID, ReviewerID: who.Principal.ID, Value: in.Value, Body: in.Body, ClientID: in.ClientID})
		return err
	})
	out := api.Verdict{ID: r.ID, Value: r.Value, Body: r.Body, Reviewer: who.Principal.Name, Created: r.Created}
	if err != nil || !accepting {
		return out, err
	}
	err = s.accept(ctx, who, asset, v, func(w *api.AssetsWrite, record func(tx *store.Tx) error) error {
		out.AssetsFile = w
		var payload []byte
		if w != nil {
			var err error
			if payload, err = json.Marshal(map[string]any{"assetsFile": w}); err != nil {
				return err
			}
		}
		return s.st.Write(ctx, func(tx *store.Tx) error {
			if record != nil {
				if err := record(tx); err != nil {
					return err
				}
			}
			_, err := tx.Emit(store.Event{Type: "verdict.added", ActorID: who.Principal.ID, AssetID: asset.ID, VersionID: v.ID, Payload: payload})
			return err
		})
	})
	return out, err
}

// PickInput is the owner's pick of one of a version's files.
type PickInput struct {
	File int64  `json:"file"` // the file's ID in the version
	Body string `json:"body"`
	// ClientID is the page's id for the pick, so a retried request finds the
	// pick the first recorded rather than recording a second.
	ClientID string `json:"clientId"`
}

// AddPick records the owner's pick of one of the files of version n of an
// asset, such as one of its candidates. A pick is not a verdict.
func (s *Service) AddPick(ctx context.Context, who Who, project, slug string, n int, in PickInput) (api.Pick, error) {
	if err := ownerOnly(who, "pick"); err != nil {
		return api.Pick{}, err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Pick{}, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.Pick{}, err
	}
	var p store.Pick
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		p, err = tx.AddPick(store.Pick{VersionID: v.ID, FileID: in.File, PickerID: who.Principal.ID, Body: in.Body, ClientID: in.ClientID})
		return err
	})
	return api.Pick{ID: p.ID, File: p.FileID, Body: p.Body, Picker: who.Principal.Name, Created: p.Created}, err
}

// VersionReviews are a version's verdicts and picks, in the order they were
// given, each pick with the file it picked.
type VersionReviews struct {
	Verdicts []api.Verdict
	Picks    []PickedFile
}

// PickedFile is a pick with the role and the name of the file it picked.
type PickedFile struct {
	api.Pick
	Role string
	Name string
}

// Reviews are the verdicts and picks of an asset's versions, by version
// number: what the owner asked for and chose, to read after the feedback
// that told of it.
func (s *Service) Reviews(ctx context.Context, project, slug string) (map[int]VersionReviews, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return nil, err
	}
	versions, err := s.st.Versions(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	verdicts, err := s.st.Verdicts(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	picks, err := s.st.AssetPicks(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	names, err := s.principals(ctx)
	if err != nil {
		return nil, err
	}
	numbers := map[string]int{}
	for _, v := range versions {
		numbers[v.ID] = v.Number
	}
	out := map[int]VersionReviews{}
	for _, r := range verdicts {
		n := numbers[r.VersionID]
		rv := out[n]
		rv.Verdicts = append(rv.Verdicts, api.Verdict{ID: r.ID, Value: r.Value, Body: r.Body, Reviewer: names[r.ReviewerID].Name, Created: r.Created})
		out[n] = rv
	}
	for _, p := range picks {
		rv := out[p.VersionNumber]
		rv.Picks = append(rv.Picks, PickedFile{Pick: api.Pick{ID: p.ID, File: p.FileID, Body: p.Body, Picker: names[p.PickerID].Name, Created: p.Created},
			Role: p.FileRole, Name: p.FileName})
		out[p.VersionNumber] = rv
	}
	return out, nil
}
