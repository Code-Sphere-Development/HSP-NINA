package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// userRegionsFile is the list of regions added in the UI ("Gerät
// hinzufügen"), in the plugin's data directory.
const userRegionsFile = "regions.json"

// maxTotalRegions caps config and UI regions together.
const maxTotalRegions = 20

type userRegionList struct {
	Regions []string `json:"regions"`
}

// userRegions persists the regions added in the UI. A zero dir means no
// storage (adding then fails).
type userRegions struct{ dir string }

func (u userRegions) path() string { return filepath.Join(u.dir, userRegionsFile) }

// load reads the list; a missing file is an empty list. Entries that are
// not a valid ARS, and repeated ones, are skipped (their number is returned).
func (u userRegions) load() (list []string, skipped int, err error) {
	if u.dir == "" {
		return nil, 0, nil
	}
	raw, err := os.ReadFile(u.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var l userRegionList
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, 0, fmt.Errorf("%s is not valid JSON: %w", userRegionsFile, err)
	}
	for _, r := range l.Regions {
		n, err := normalizeARS(r)
		if err != nil || slices.Contains(list, n) {
			skipped++
			continue
		}
		list = append(list, n)
	}
	return list, skipped, nil
}

// save writes the list atomically (temporary file, synced, renamed), mode 0600.
func (u userRegions) save(list []string) error {
	if u.dir == "" {
		return errors.New("no data directory")
	}
	if err := os.MkdirAll(u.dir, 0o700); err != nil {
		return err
	}
	if list == nil {
		list = []string{}
	}
	raw, err := json.MarshalIndent(userRegionList{Regions: list}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(u.dir, userRegionsFile+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), u.path())
}

// mergeRegions: configuration first (it wins), then UI regions, no ARS twice.
func mergeRegions(cfg, user []string) []string {
	var out []string
	for _, l := range [][]string{cfg, user} {
		for _, r := range l {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}
