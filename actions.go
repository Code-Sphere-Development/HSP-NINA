package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// The actions of the UI pages (plugin.yaml, all admin-only): list, search,
// add, remove; status and refresh are in main.go. Errors carry codes the
// page translates (nina.err.<code>).

func errCode(code, msg string) error { return pluginsdk.Errorf(code, "%s", msg) }

// decodeARS reads {ars} and normalises it; unknown fields are rejected.
func decodeARS(payload json.RawMessage) (string, error) {
	var in struct {
		ARS string `json:"ars"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if len(payload) == 0 || dec.Decode(&in) != nil {
		return "", errCode("invalid_args", "payload must be {\"ars\": \"...\"}")
	}
	ars, err := normalizeARS(in.ARS)
	if err != nil {
		return "", errCode("invalid_args", "ars must be a 12-digit regional key")
	}
	return ars, nil
}

func (h *handler) actionSearch(payload json.RawMessage) (any, error) {
	var in struct {
		Q string `json:"q"`
	}
	if len(payload) > 0 && json.Unmarshal(payload, &in) != nil {
		return nil, errCode("invalid_args", "payload must be {\"q\": \"...\"}")
	}
	if len([]rune(in.Q)) > 100 {
		in.Q = string([]rune(in.Q)[:100])
	}
	h.mu.Lock()
	m := h.mon
	h.mu.Unlock()
	return map[string]any{"results": search(in.Q, func(ars string) bool { return m != nil && m.watches(ars) })}, nil
}

// regionRow is one region in the list: name from the table, whether it comes
// from the configuration or from the UI.
func (h *handler) actionList() any {
	h.mu.Lock()
	m, cfg := h.mon, h.cfg
	h.mu.Unlock()
	rows := []map[string]any{}
	if m != nil {
		for _, st := range m.status() {
			ars, _ := st["region"].(string)
			row := map[string]any{"ars": ars, "name": displayName(ars), "state": "", "source": "ui",
				"active": st["active"], "polled": st["polled"], "last_error": st["last_error"]}
			if r, ok := lookupRegion(ars); ok {
				row["state"] = r.State
			}
			if slices.Contains(cfg.Regions, ars) {
				row["source"] = "config"
			}
			rows = append(rows, row)
		}
	}
	slices.SortStableFunc(rows, func(a, b map[string]any) int {
		if c := strings.Compare(fold(a["name"].(string)), fold(b["name"].(string))); c != 0 {
			return c
		}
		return strings.Compare(a["ars"].(string), b["ars"].(string))
	})
	return map[string]any{"regions": rows}
}

func (h *handler) actionAdd(payload json.RawMessage) (any, error) {
	ars, err := decodeARS(payload)
	if err != nil {
		return nil, err
	}
	r, ok := lookupRegion(ars)
	if !ok {
		return nil, errCode("unknown_region", "no such Kreis in the regional key table")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.mon == nil {
		return nil, errCode("not_configured", "the plugin configuration is invalid")
	}
	if h.mon.watches(ars) {
		return nil, errCode("duplicate", "region already added")
	}
	if len(h.mon.snapshot()) >= maxTotalRegions {
		return nil, errCode("too_many", "too many regions")
	}
	next := append(slices.Clone(h.userList), ars)
	if err := h.user.save(next); err != nil {
		h.out.Logf("warn", "saving the regions failed: %v", err)
		return nil, errCode("storage_failed", "saving failed")
	}
	h.userList = next
	h.mon.addRegion(ars)
	if h.refresh != nil {
		select {
		case h.refresh <- struct{}{}:
		default:
		}
	}
	return map[string]any{"ars": ars, "name": r.Name, "state": r.State}, nil
}

func (h *handler) actionRemove(payload json.RawMessage) (any, error) {
	ars, err := decodeARS(payload)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.Contains(h.cfg.Regions, ars) && h.configured {
		return nil, errCode("in_config", "remove it in the plugin configuration")
	}
	i := slices.Index(h.userList, ars)
	if i < 0 || h.mon == nil {
		return nil, errCode("not_found", "region not found")
	}
	next := slices.Delete(slices.Clone(h.userList), i, i+1)
	if err := h.user.save(next); err != nil {
		h.out.Logf("warn", "saving the regions failed: %v", err)
		return nil, errCode("storage_failed", "saving failed")
	}
	h.userList = next
	h.mon.removeRegion(ars)
	return map[string]any{"removed": ars}, nil
}
