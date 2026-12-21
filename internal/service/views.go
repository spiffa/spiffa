package service

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// saveViews is what only the owner may do with an asset's saved views.
const saveViews = "save views"

// SaveView keeps v as the asset's saved view key, 1 to 9, in its meta's
// views, with the time it is saved, replacing the view saved there before.
// v needs its camera, an object; its view, when given, is an object too.
// Only the owner saves views.
func (s *Service) SaveView(ctx context.Context, who Who, project, slug, key string, v api.SavedView) error {
	if err := ownerOnly(who, saveViews); err != nil {
		return err
	}
	if err := checkViewKey(key); err != nil {
		return err
	}
	if !isObject(v.Camera) {
		return invalidf("a saved view needs its camera")
	}
	if bytes.Equal(bytes.TrimSpace(v.View), []byte("null")) {
		v.View = nil
	}
	if v.View != nil && !isObject(v.View) {
		return invalidf("a saved view's view is an object")
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return err
	}
	v.Updated = store.Now()
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetAssetView(asset.ID, key, raw) })
}

// DeleteView takes the asset's saved view key, 1 to 9, away; a key with no
// view saved stays as it is. Only the owner deletes views.
func (s *Service) DeleteView(ctx context.Context, who Who, project, slug, key string) error {
	if err := ownerOnly(who, saveViews); err != nil {
		return err
	}
	if err := checkViewKey(key); err != nil {
		return err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return err
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetAssetView(asset.ID, key, nil) })
}

// checkViewKey refuses a saved view's key other than 1 to 9.
func checkViewKey(key string) error {
	if len(key) != 1 || key[0] < '1' || key[0] > '9' {
		return invalidf("views are numbered 1 to 9")
	}
	return nil
}

// isObject says whether raw is a JSON object.
func isObject(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && m != nil
}
