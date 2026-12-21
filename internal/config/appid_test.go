package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The desktop app and the rest of Spiffa have one identifier.
func TestAppIDMatchesTheApp(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "app", "src-tauri", "tauri.conf.json"))
	if err != nil {
		t.Fatal(err)
	}
	var conf struct {
		Identifier string `json:"identifier"`
	}
	if err := json.Unmarshal(data, &conf); err != nil {
		t.Fatal(err)
	}
	if conf.Identifier != AppID {
		t.Errorf("the app's identifier is %q, want AppID, %q", conf.Identifier, AppID)
	}
}
