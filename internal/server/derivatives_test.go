package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

func TestDerivativesRouteAndOwnerRetry(t *testing.T) {
	s := newTestServer(t)
	hash := s.publishImage("char-06").Files[0].Hash
	route := "/api/derivatives/image-thumb/" + hash
	// a thumbnail that failed, as the queue leaves one
	key := store.DerivativeKey{Source: hash, Recipe: "image-thumb", Rev: 1}
	err := s.st.Write(t.Context(), func(tx *store.Tx) error {
		if _, err := tx.EnqueueDerivative(store.Derivative{DerivativeKey: key, Lane: "image"}); err != nil {
			return err
		}
		if _, err := tx.ClaimDerivative("image", store.Now()); err != nil {
			return err
		}
		return tx.FailDerivative(key, "bad png", "stamp", 0)
	})
	if err != nil {
		t.Fatal(err)
	}

	agent := s.agent("claude-code")
	var got []api.Derivative
	agent.json(http.MethodGet, route, nil, http.StatusOK, &got)
	if len(got) != 1 || got[0].Recipe != "image-thumb" || got[0].Rev != 1 || string(got[0].Params) != "{}" || got[0].State != "failed" ||
		got[0].Error != "bad png" || got[0].Output != "" || got[0].Created == "" || got[0].Finished == "" {
		t.Fatalf("GET %s = %+v, want the failed thumbnail", route, got)
	}
	if e := agent.errorOf(http.MethodPost, route+"/retry", nil, http.StatusForbidden); e != "only the owner can retry thumbnails and previews" {
		t.Errorf("an agent's retry: %q", e)
	}
	s.json(http.MethodPost, route+"/retry", nil, http.StatusOK, nil)
	s.json(http.MethodGet, route, nil, http.StatusOK, &got)
	if len(got) != 1 || got[0].State != "queued" || got[0].Error != "" {
		t.Errorf("after the owner's retry = %+v, want queued again", got)
	}

	other := strings.Repeat("0", 64)
	s.json(http.MethodGet, "/api/derivatives/image-thumb/"+other, nil, http.StatusOK, &got)
	if len(got) != 0 {
		t.Errorf("the thumbnails and previews of a blob without any = %+v", got)
	}
	if e := s.errorOf(http.MethodPost, "/api/derivatives/image-thumb/"+other+"/retry", nil, http.StatusNotFound); e != "no image-thumb of "+other {
		t.Errorf("retrying what is not there: %q", e)
	}
	if e := s.errorOf(http.MethodGet, "/api/derivatives/image-thumb/abc", nil, http.StatusBadRequest); !strings.HasPrefix(e, `blob hash "abc"`) {
		t.Errorf("a hash that is not one: %q", e)
	}
}

// The stats of a version's model, by role (model when left out).
func TestVersionStatsRoute(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("poster")
	for _, path := range []string{"/api/assets/poster/-/versions/1/stats", "/api/assets/poster/-/versions/1/stats?role=model"} {
		if e := s.errorOf(http.MethodGet, path, nil, http.StatusNotFound); e != "v1 of poster has no .glb file in role model" {
			t.Errorf("GET %s: %q", path, e)
		}
	}
	if e := s.errorOf(http.MethodGet, "/api/assets/poster/-/versions/1/stats?role=hat", nil, http.StatusBadRequest); e != `role "hat": Spiffa does not know it` {
		t.Errorf("an unknown role: %q", e)
	}
}
