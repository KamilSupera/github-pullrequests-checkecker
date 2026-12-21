package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Prefs are the choices the user made in the app that should survive a
// restart. The zero value means "nothing chosen yet".
type Prefs struct {
	// SortField is "updated", "created" or "number"; empty means the
	// default order.
	SortField string `json:"sort_field,omitempty"`
	SortAsc   bool   `json:"sort_asc,omitempty"`
}

func prefsPath() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "prefs.json"), nil
}

// LoadPrefs returns the saved preferences, or the zero value when there
// are none or the file cannot be read.
func LoadPrefs() Prefs {
	var p Prefs
	path, err := prefsPath()
	if err != nil {
		return p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return p
	}
	if json.Unmarshal(b, &p) != nil {
		return Prefs{}
	}
	return p
}

// Save writes the preferences to disk. Best-effort: errors are swallowed.
func (p Prefs) Save() {
	path, err := prefsPath()
	if err != nil {
		return
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}
