package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func TestRegionTable(t *testing.T) {
	tab := regions()
	if len(tab.list) < 390 {
		t.Fatalf("only %d regions", len(tab.list))
	}
	names := map[string]string{}
	for _, r := range tab.list {
		if n, err := normalizeARS(r.ARS); err != nil || n != r.ARS || len(r.ARS) != 12 {
			t.Errorf("ARS %q is not Kreis level", r.ARS)
		}
		if r.Name == "" || r.State == "" || r.Official == "" {
			t.Errorf("incomplete %+v", r)
		}
		if o, dup := names[r.Name]; dup {
			t.Errorf("name %q twice: %s %s", r.Name, o, r.ARS)
		}
		names[r.Name] = r.ARS
	}
	for ars, want := range map[string]string{"053780000000": "Rheinisch-Bergischer Kreis", "091620000000": "München",
		"091840000000": "Landkreis München", "053150000000": "Köln", "110000000000": "Berlin", "020000000000": "Hamburg",
		"091630000000": "Rosenheim", "091870000000": "Landkreis Rosenheim", "053340000000": "Städteregion Aachen"} {
		if got := displayName(ars); got != want {
			t.Errorf("displayName(%s) = %q, want %q", ars, got, want)
		}
	}
	if displayName("999990000000") != "999990000000" {
		t.Error("unknown key must show the ARS")
	}
	if regionName("053780000000") != "NINA Rheinisch-Bergischer Kreis" || regionName("999990000000") != "NINA 999990000000" {
		t.Error("device naming")
	}
}

func names(h []searchHit) []string {
	var out []string
	for _, x := range h {
		out = append(out, x.Name)
	}
	return out
}

func TestSearch(t *testing.T) {
	// A municipality finds its Kreis.
	h := search("Rösrath", nil)
	if len(h) == 0 || h[0].Name != "Rheinisch-Bergischer Kreis" || h[0].Via != "Rösrath" || h[0].ARS != "053780000000" {
		t.Fatalf("Rösrath: %+v", h)
	}
	// Umlauts, case, ae/oe/ue and punctuation do not matter.
	for _, q := range []string{"rosrath", "ROESRATH", "  rösrath ", "Rosrath"} {
		if h := search(q, nil); len(h) == 0 || h[0].ARS != "053780000000" {
			t.Errorf("%q: %v", q, names(h))
		}
	}
	if h := search("Duesseldorf", nil); len(h) == 0 || h[0].Name != "Düsseldorf" {
		t.Errorf("Duesseldorf: %v", names(h))
	}
	if h := search("köln", nil); len(h) == 0 || h[0].Name != "Köln" || h[0].Via != "" {
		t.Errorf("köln: %+v", h)
	}
	// Prefix before substring; Kreis names before municipality names.
	h = search("rosen", nil)
	if len(h) < 3 || h[0].Via != "" || h[1].Via != "" || h[2].Via == "" ||
		(h[0].Name != "Rosenheim" && h[0].Name != "Landkreis Rosenheim") {
		t.Errorf("rosen: the two Rosenheim (Kreis name prefix) must come before municipality matches: %v", names(h))
	}
	h = search("kreis", nil)
	if len(h) == 0 || len(h) > maxHits {
		t.Errorf("kreis: %d hits", len(h))
	}
	for i := 1; i < len(h); i++ {
		if h[i-1].tier > h[i].tier || (h[i-1].tier == h[i].tier && fold(h[i-1].Name) > fold(h[i].Name)) {
			t.Errorf("order broken at %d: %v", i, names(h))
		}
	}
	seen := map[string]bool{}
	for _, x := range h {
		if seen[x.ARS] {
			t.Errorf("%s twice", x.ARS)
		}
		seen[x.ARS] = true
	}
	// Too short, nothing, flag.
	if len(search("a", nil)) != 0 || len(search("", nil)) != 0 || len(search("qqqqzzzz", nil)) != 0 {
		t.Error("short or unknown query returned hits")
	}
	h = search("Rösrath", func(ars string) bool { return ars == "053780000000" })
	if !h[0].Added {
		t.Error("added flag missing")
	}
	if h := search("Rösrath", func(string) bool { return false }); h[0].Added {
		t.Error("added flag set")
	}
}

func newUIHandler(t *testing.T, dir string, cfg string) (*handler, *fakeSink, *fakeNINA) {
	t.Helper()
	f := newFake(t)
	for _, k := range regions().list {
		f.setDash(k.ARS)
	}
	out := &fakeSink{}
	h := &handler{base: f.srv.URL, dataDir: &dir, manual: true}
	if err := h.start(t.Context(), out, json.RawMessage(cfg)); err != nil {
		t.Fatal(err)
	}
	return h, out, f
}

func call(t *testing.T, h *handler, action, payload string) (map[string]any, error) {
	t.Helper()
	b, err := h.Action(t.Context(), action, json.RawMessage(payload))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func errCodeOf(err error) string {
	if e, ok := err.(*pluginsdk.Error); ok {
		return e.Code
	}
	return ""
}

func TestAddRemoveList(t *testing.T) {
	dir := t.TempDir()
	h, out, _ := newUIHandler(t, dir, `{}`)
	const ars = "053780000000"

	res, err := call(t, h, "search", `{"q":"Rösrath"}`)
	if err != nil {
		t.Fatal(err)
	}
	if hit := res["results"].([]any)[0].(map[string]any); hit["ars"] != ars || hit["added"] != false {
		t.Errorf("search = %v", hit)
	}

	// A Gemeinde key is accepted and becomes its Kreis (normalised).
	added, err := call(t, h, "add", `{"ars":"053780028028"}`)
	if err != nil || added["ars"] != ars || added["name"] != "Rheinisch-Bergischer Kreis" {
		t.Fatalf("add = %v %v", added, err)
	}
	if len(out.devices) != 1 || out.devices[0].ExternalID != ars || out.devices[0].Name != "NINA Rheinisch-Bergischer Kreis" {
		t.Fatalf("devices = %+v", out.devices)
	}
	if res, _ := call(t, h, "search", `{"q":"Rösrath"}`); res["results"].([]any)[0].(map[string]any)["added"] != true {
		t.Error("added flag not set after add")
	}

	// First poll of the new region announces nothing, later new warnings do.
	f := h.mon
	f.cl = newClient(h.base)
	// (the fake serves empty dashboards: poll, then add a warning)
	h.mon.round(t.Context())
	list, _ := call(t, h, "list", ``)
	rows := list["regions"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["source"] != "ui" || rows[0].(map[string]any)["polled"] != true {
		t.Errorf("list = %v", rows)
	}

	// Errors.
	for _, tc := range []struct{ payload, code string }{
		{`{"ars":"053780000000"}`, "duplicate"},
		{`{"ars":"999990000000"}`, "unknown_region"},
		{`{"ars":"abc"}`, "invalid_args"},
		{`{"ars":"05378","x":1}`, "invalid_args"},
		{``, "invalid_args"},
	} {
		if _, err := call(t, h, "add", tc.payload); errCodeOf(err) != tc.code {
			t.Errorf("add %s: %v, want %s", tc.payload, err, tc.code)
		}
	}
	if _, err := call(t, h, "remove", `{"ars":"091620000000"}`); errCodeOf(err) != "not_found" {
		t.Errorf("remove unknown: %v", err)
	}

	// Persisted, 0600.
	b, err := os.ReadFile(filepath.Join(dir, userRegionsFile))
	if err != nil || !strings.Contains(string(b), ars) {
		t.Fatalf("regions.json: %q %v", b, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, userRegionsFile)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}

	// Remove.
	if _, err := call(t, h, "remove", `{"ars":"`+ars+`"}`); err != nil {
		t.Fatal(err)
	}
	if len(out.removed) != 1 || out.removed[0] != ars {
		t.Errorf("removed = %v", out.removed)
	}
	if list, _ := call(t, h, "list", ``); len(list["regions"].([]any)) != 0 {
		t.Errorf("list after remove = %v", list)
	}
	if l, _, _ := (userRegions{dir: dir}).load(); len(l) != 0 {
		t.Errorf("stored after remove: %v", l)
	}
}

func TestPersistenceRoundTripAndRestart(t *testing.T) {
	dir := t.TempDir()
	h, _, _ := newUIHandler(t, dir, `{}`)
	for _, a := range []string{"053780000000", "091620000000"} {
		if _, err := call(t, h, "add", `{"ars":"`+a+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	// A new process reads the same file and watches both.
	h2, out2, _ := newUIHandler(t, dir, `{}`)
	if len(out2.devices) != 2 {
		t.Fatalf("devices after restart = %d", len(out2.devices))
	}
	list, _ := call(t, h2, "list", ``)
	rows := list["regions"].([]any)
	// Sorted by name: München before Rheinisch-Bergischer Kreis.
	if rows[0].(map[string]any)["name"] != "München" || rows[1].(map[string]any)["name"] != "Rheinisch-Bergischer Kreis" {
		t.Errorf("order = %v", rows)
	}
}

func TestUserRegionsFileDamaged(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, userRegionsFile), []byte(`{"regions":["053780000000","bad","053780000000","09162"]}`), 0o600)
	l, skipped, err := (userRegions{dir: dir}).load()
	if err != nil || len(l) != 2 || skipped != 2 || l[0] != "053780000000" || l[1] != "091620000000" {
		t.Errorf("load = %v %d %v", l, skipped, err)
	}
	_ = os.WriteFile(filepath.Join(dir, userRegionsFile), []byte(`{nope`), 0o600)
	if _, _, err := (userRegions{dir: dir}).load(); err == nil {
		t.Error("damaged file accepted")
	}
	if err := (userRegions{}).save(nil); err == nil {
		t.Error("save without data dir succeeded")
	}
}

func TestMergeWithConfig(t *testing.T) {
	if got := mergeRegions([]string{arsB, arsA}, []string{arsA, "053780000000"}); strings.Join(got, ",") != arsB+","+arsA+",053780000000" {
		t.Errorf("merge = %v", got)
	}
	dir := t.TempDir()
	_ = (userRegions{dir: dir}).save([]string{arsA, "053780000000"})
	h, out, _ := newUIHandler(t, dir, `{"regions":["09162"]}`)
	if len(out.devices) != 2 {
		t.Fatalf("devices = %d, want 2 (config wins, deduped)", len(out.devices))
	}
	list, _ := call(t, h, "list", ``)
	src := map[string]any{}
	for _, r := range list["regions"].([]any) {
		m := r.(map[string]any)
		src[m["ars"].(string)] = m["source"]
	}
	if src[arsA] != "config" || src["053780000000"] != "ui" {
		t.Errorf("sources = %v", src)
	}
	// A config region cannot be removed in the UI; it is device-named after the Kreis.
	if _, err := call(t, h, "remove", `{"ars":"`+arsA+`"}`); errCodeOf(err) != "in_config" {
		t.Errorf("remove config region: %v", err)
	}
	if out.devices[0].Name != "NINA München" {
		t.Errorf("config region device name = %q", out.devices[0].Name)
	}
	// Adding a config region again is a duplicate.
	if _, err := call(t, h, "add", `{"ars":"`+arsA+`"}`); errCodeOf(err) != "duplicate" {
		t.Errorf("add config region: %v", err)
	}
}

func TestAddNoStorageAndCap(t *testing.T) {
	empty := ""
	f := newFake(t)
	out := &fakeSink{}
	h := &handler{base: f.srv.URL, dataDir: &empty, manual: true}
	_ = h.start(t.Context(), out, json.RawMessage(`{}`))
	if _, err := call(t, h, "add", `{"ars":"053780000000"}`); errCodeOf(err) != "storage_failed" {
		t.Errorf("add without data dir: %v", err)
	}
	if h.mon.watches("053780000000") {
		t.Error("region added although saving failed")
	}
	dir := t.TempDir()
	h, _, _ = newUIHandler(t, dir, `{}`)
	for i := 0; i < maxTotalRegions; i++ {
		if _, err := call(t, h, "add", `{"ars":"`+regions().list[i].ARS+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := call(t, h, "add", `{"ars":"`+regions().list[maxTotalRegions].ARS+`"}`); errCodeOf(err) != "too_many" {
		t.Errorf("cap: %v", err)
	}
}

func TestNewRegionIsQuietThenFires(t *testing.T) {
	dir := t.TempDir()
	h, out, f := newUIHandler(t, dir, `{}`)
	const ars = "053780000000"
	if _, err := call(t, h, "add", `{"ars":"`+ars+`"}`); err != nil {
		t.Fatal(err)
	}
	f.setDash(ars, f.item("w1", "MOWAS", "Severe", "Alert", "Alt", "1"))
	h.mon.round(t.Context())
	if n := len(out.events(ars)); n != 0 {
		t.Fatalf("first poll of a new region fired %d events", n)
	}
	f.setDash(ars, f.item("w1", "MOWAS", "Severe", "Alert", "Alt", "1"), f.item("w2", "MOWAS", "Minor", "Alert", "Neu", "1"))
	h.mon.now = func() time.Time { return time.Now().Add(5 * time.Minute) }
	h.mon.round(t.Context())
	if ev := out.events(ars); len(ev) != 1 || ev[0]["id"] != "w2" {
		t.Errorf("events = %v", ev)
	}
	// Removing and re-adding does not replay old warnings as new... a re-added
	// region is a first poll again.
	if _, err := call(t, h, "remove", `{"ars":"`+ars+`"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, h, "add", `{"ars":"`+ars+`"}`); err != nil {
		t.Fatal(err)
	}
	before := len(out.events(ars))
	h.mon.now = func() time.Time { return time.Now().Add(10 * time.Minute) }
	h.mon.round(t.Context())
	if n := len(out.events(ars)); n != before {
		t.Errorf("re-added region fired %d events", n-before)
	}
}
