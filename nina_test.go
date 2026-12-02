package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func TestNormalizeARS(t *testing.T) {
	ok := map[string]string{
		"091620000000":   "091620000000",
		"091621234567":   "091620000000", // Gemeinde level: last seven digits become zeros
		"09162":          "091620000000",
		" 053150000000 ": "053150000000",
	}
	for in, want := range ok {
		got, err := normalizeARS(in)
		if err != nil || got != want {
			t.Errorf("normalizeARS(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "9162", "0916200000", "09162000000a", "../etc/passwd", "09162000000000", "０９１６２０００００００"} {
		if _, err := normalizeARS(bad); err == nil {
			t.Errorf("normalizeARS(%q) accepted", bad)
		}
	}
}

func TestParseConfig(t *testing.T) {
	c, err := parseConfig(json.RawMessage(`{"regions":["091621234567","09162","053150000000"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Regions) != 2 || c.Regions[0] != arsA || c.Regions[1] != arsB {
		t.Errorf("regions = %v", c.Regions)
	}
	if c.PollMinutes != 5 || c.MinSeverity != "minor" || !c.IncludeDWD || !c.IgnoreAllClear {
		t.Errorf("defaults wrong: %+v", c)
	}
	c, err = parseConfig(json.RawMessage(`{"regions":"09162, 05315\n11000","poll_minutes":60,"min_severity":"Severe","include_dwd":false,"ignore_all_clear":false}`))
	if err != nil || len(c.Regions) != 3 || c.PollMinutes != 60 || c.MinSeverity != "severe" || c.IncludeDWD || c.IgnoreAllClear {
		t.Errorf("comma separated / overrides: %+v, %v", c, err)
	}
	bad := []string{`{"regions":["abc"]}`, `{"regions":["09162"],"poll_minutes":0}`,
		`{"regions":["09162"],"poll_minutes":61}`, `{"regions":["09162"],"min_severity":"huge"}`, `{"regions":5}`, `[1]`,
		`{"regions":["01001","02002","03003","04004","05005","06006","07007","08008","09009","10010","11011"]}`}
	for _, b := range bad {
		if _, err := parseConfig(json.RawMessage(b)); err == nil {
			t.Errorf("accepted %s", b)
		}
	}
	// Regions are optional: places are added in "Gerät hinzufügen".
	for _, ok := range []string{`{}`, `{"regions":[]}`, ``} {
		c, err := parseConfig(json.RawMessage(ok))
		if err != nil || len(c.Regions) != 0 {
			t.Errorf("config %q: %+v, %v", ok, c, err)
		}
	}
}

func TestMappingDashboardAndDetails(t *testing.T) {
	r := newRig(t, nil)
	r.f.setDash(arsA, r.f.item("mow.DE-NW-1", "MOWAS", "Severe", "Alert", "Gefahrstoff Musterstadt", "h1"))
	r.poll(t)

	if st, _ := r.out.last(capID(arsA, keyActive)); st.v["on"] != true {
		t.Errorf("active = %v", st.v)
	}
	st, _ := r.out.last(capID(arsA, keyCount))
	if st.v["value"] != float64(1) {
		t.Errorf("count = %v", st.v)
	}
	list := st.v["warnings"].([]any)
	w := list[0].(map[string]any)
	if w["id"] != "mow.DE-NW-1" || w["severity"] != "severe" || w["provider"] != "MOWAS" || w["headline"] != "Gefahrstoff Musterstadt" || w["expires"] == nil {
		t.Errorf("warning list = %v", w)
	}
	if st, _ := r.out.last(capID(arsA, keyHighest)); st.v["value"] != "severe" {
		t.Errorf("highest = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsA, keyDescription)); st.v["value"] != "Es ist etwas passiert\nWeitere & Informationen" {
		t.Errorf("description = %q", st.v["value"])
	}
	if st, _ := r.out.last(capID(arsA, keyInstruction)); st.v["value"] != "Fenster schließen." {
		t.Errorf("instruction = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsA, keySender)); st.v["value"] != "Leitstelle Musterstadt" {
		t.Errorf("sender = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsA, keyStart)); st.v["value"] != "2026-12-01T10:05:00+01:00" {
		t.Errorf("start = %v", st.v) // no start on the dashboard: the onset of the detail
	}
}

func TestEmptyRegion(t *testing.T) {
	r := newRig(t, nil)
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyActive)); st.v["on"] != false {
		t.Errorf("active = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsA, keyHighest)); st.v["value"] != "none" {
		t.Errorf("highest = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsA, keyEnd)); st.nilV || st.v["value"] != nil {
		t.Errorf("end = %+v", st)
	}
}

func TestSeverityFilter(t *testing.T) {
	r := newRig(t, func(c *config) { c.MinSeverity = "severe" })
	r.f.setDash(arsA,
		r.f.item("a", "MOWAS", "Minor", "Alert", "klein", "1"),
		r.f.item("b", "MOWAS", "Moderate", "Alert", "mittel", "1"),
		r.f.item("c", "MOWAS", "Severe", "Alert", "schwer", "1"),
		r.f.item("d", "KATWARN", "Extreme", "Alert", "extrem", "1"))
	r.poll(t)
	st, _ := r.out.last(capID(arsA, keyCount))
	if got := ids(anyList(st.v["warnings"])); strings.Join(got, ",") != "c,d" {
		t.Errorf("kept %v", got)
	}
	if r.f.hitCount("/warnings/a.json") != 0 {
		t.Error("details of a filtered warning fetched")
	}
	if st, _ := r.out.last(capID(arsA, keyHighest)); st.v["value"] != "extreme" {
		t.Errorf("highest = %v", st.v)
	}
}

func anyList(v any) []map[string]any {
	var out []map[string]any
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func TestDWDToggle(t *testing.T) {
	for _, include := range []bool{true, false} {
		r := newRig(t, func(c *config) { c.IncludeDWD = include })
		r.f.setDash(arsA, r.f.item("dwd.1", "DWD", "Moderate", "Alert", "Sturm", "1"), r.f.item("m.1", "MOWAS", "Minor", "Alert", "x", "1"))
		r.poll(t)
		st, _ := r.out.last(capID(arsA, keyCount))
		want := 2
		if !include {
			want = 1
		}
		if st.v["value"] != float64(want) {
			t.Errorf("include_dwd=%v: count %v, want %d", include, st.v["value"], want)
		}
		if !include && r.f.hitCount("/warnings/dwd.1.json") != 0 {
			t.Error("DWD detail fetched although DWD is off")
		}
	}
}

func TestAllClear(t *testing.T) {
	items := func(r *rig) []map[string]any {
		return []map[string]any{
			r.f.item("cancel", "MOWAS", "Minor", "Cancel", "Warnung beendet", "1"),
			r.f.item("ent", "MOWAS", "Minor", "Update", "Entwarnung: Rauchgase", "1"),
			r.f.item("real", "MOWAS", "Minor", "Alert", "Rauchgase", "1"),
		}
	}
	r := newRig(t, nil)
	r.f.setDash(arsA, items(r)...)
	r.poll(t)
	st, _ := r.out.last(capID(arsA, keyCount))
	if got := ids(anyList(st.v["warnings"])); strings.Join(got, ",") != "real" {
		t.Errorf("dropped all-clear: kept %v", got)
	}
	r = newRig(t, func(c *config) { c.IgnoreAllClear = false })
	r.f.setDash(arsA, items(r)...)
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyCount)); st.v["value"] != float64(3) {
		t.Errorf("ignore_all_clear=false: count %v", st.v["value"])
	}
}

func TestEventFiresOnceAndNotOnFirstPoll(t *testing.T) {
	r := newRig(t, nil)
	r.f.setDash(arsA, r.f.item("w1", "MOWAS", "Severe", "Alert", "Alt", "1"))
	r.poll(t) // first poll: only remembered
	if n := len(r.out.events(arsA)); n != 0 {
		t.Fatalf("first poll fired %d events", n)
	}
	r.poll(t)
	if n := len(r.out.events(arsA)); n != 0 {
		t.Fatalf("unchanged warning fired %d events", n)
	}
	r.f.setDash(arsA, r.f.item("w1", "MOWAS", "Severe", "Alert", "Alt", "1"), r.f.item("w2", "KATWARN", "Moderate", "Alert", "Neu", "1"))
	r.poll(t)
	ev := r.out.events(arsA)
	if len(ev) != 1 {
		t.Fatalf("events = %v", ev)
	}
	e := ev[0]
	if e["event"] != "moderate" || e["id"] != "w2" || e["headline"] != "Neu" || e["severity"] != "moderate" || e["provider"] != "KATWARN" || e["region"] != arsA || e["seq"] == nil {
		t.Errorf("event = %v", e)
	}
	r.poll(t)
	r.poll(t)
	if n := len(r.out.events(arsA)); n != 1 {
		t.Errorf("re-fired: %d events", n)
	}
	// Gone and back: not new again.
	r.f.setDash(arsA)
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w2", "KATWARN", "Moderate", "Alert", "Neu", "1"))
	r.poll(t)
	if n := len(r.out.events(arsA)); n != 1 {
		t.Errorf("reappeared warning fired again: %d", n)
	}
}

func TestEventSeqIncreases(t *testing.T) {
	r := newRig(t, nil)
	r.poll(t)
	r.f.setDash(arsA, r.f.item("a", "MOWAS", "Minor", "Alert", "A", "1"), r.f.item("b", "MOWAS", "Minor", "Alert", "B", "1"))
	r.poll(t)
	ev := r.out.events(arsA)
	if len(ev) != 2 || ev[0]["seq"].(float64) >= ev[1]["seq"].(float64) {
		t.Errorf("events = %v", ev)
	}
}

func TestSeverityRiseRefires(t *testing.T) {
	r := newRig(t, nil)
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Alert", "T", "1"))
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Severe", "Update", "T", "2"))
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Moderate", "Update", "T", "3")) // drop: silent
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Severe", "Update", "T", "4")) // back to the announced level: silent
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Extreme", "Update", "T", "5"))
	r.poll(t)
	var got []string
	for _, e := range r.out.events(arsA) {
		got = append(got, e["severity"].(string))
	}
	if strings.Join(got, ",") != "minor,severe,extreme" {
		t.Errorf("events = %v", got)
	}
}

func TestNoFireAfterRestartWithPersistedIDs(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f := newFake(t)
	f.setDash(arsA, f.item("old", "MOWAS", "Severe", "Alert", "Alt", "1"))
	run := func(st *store) *fakeSink {
		out := &fakeSink{}
		cfg := config{Regions: []string{arsA}, PollMinutes: 5, MinSeverity: "minor", IncludeDWD: true, IgnoreAllClear: true}
		m := newMonitor(newClient(f.srv.URL), out, cfg, "de", st, func() time.Time { return now }, false)
		m.round(t.Context())
		return out
	}
	st := loadStore(dir, now, func(string) {})
	if n := len(run(st).events(arsA)); n != 0 {
		t.Fatalf("first run fired %d", n)
	}
	// Restart: the store is read from disk. A warning that arrived meanwhile fires, the old one does not.
	f.setDash(arsA, f.item("old", "MOWAS", "Severe", "Alert", "Alt", "1"), f.item("new", "MOWAS", "Minor", "Alert", "Neu", "1"))
	now = now.Add(time.Hour)
	ev := run(loadStore(dir, now, func(string) {})).events(arsA)
	if len(ev) != 1 || ev[0]["id"] != "new" {
		t.Errorf("after restart: %v", ev)
	}
	// Restart again: nothing.
	now = now.Add(time.Hour)
	if n := len(run(loadStore(dir, now, func(string) {})).events(arsA)); n != 0 {
		t.Errorf("third run fired %d", n)
	}
	fi, err := os.Stat(filepath.Join(dir, storeFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("store file: %v %v", fi, err)
	}
}

func TestNoFireWithoutPersistence(t *testing.T) {
	// Without a data directory every start is a first poll.
	f := newFake(t)
	f.setDash(arsA, f.item("old", "MOWAS", "Severe", "Alert", "Alt", "1"))
	for i := 0; i < 2; i++ {
		out := &fakeSink{}
		cfg := config{Regions: []string{arsA}, PollMinutes: 5, MinSeverity: "minor", IncludeDWD: true, IgnoreAllClear: true}
		m := newMonitor(newClient(f.srv.URL), out, cfg, "de", loadStore("", time.Now(), func(string) {}), time.Now, false)
		m.round(t.Context())
		if n := len(out.events(arsA)); n != 0 {
			t.Errorf("start %d fired %d", i, n)
		}
	}
}

func TestDamagedStoreStartsQuiet(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, storeFile), []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warned string
	st := loadStore(dir, time.Now(), func(m string) { warned = m })
	if warned == "" || st.known(arsA) {
		t.Errorf("damaged store: warned=%q", warned)
	}
}

func TestDetailCache(t *testing.T) {
	r := newRig(t, nil)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Alert", "T", "h1"))
	r.poll(t)
	r.poll(t)
	r.poll(t)
	if n := r.f.hitCount("/warnings/w.json"); n != 1 {
		t.Errorf("detail fetched %d times for an unchanged warning", n)
	}
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Update", "T neu", "h2"))
	r.poll(t)
	if n := r.f.hitCount("/warnings/w.json"); n != 2 {
		t.Errorf("detail fetched %d times after a new hash, want 2", n)
	}
	if st, _ := r.out.last(capID(arsA, keyHeadline)); st.v["value"] != "T neu" {
		t.Errorf("headline = %v", st.v)
	}
	// Gone from the dashboard: cache entry dropped, a new one is fetched.
	r.f.setDash(arsA)
	r.poll(t)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Alert", "T", "h2"))
	r.poll(t)
	if n := r.f.hitCount("/warnings/w.json"); n != 3 {
		t.Errorf("detail fetched %d times, want 3", n)
	}
}

func TestDetailFailureFallsBackToDashboardAndRetries(t *testing.T) {
	r := newRig(t, nil)
	it := r.f.item("w", "MOWAS", "Severe", "Alert", "Nur Schlagzeile", "h")
	r.f.detailErr["w"] = 500
	r.f.setDash(arsA, it)
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyHeadline)); st.v["value"] != "Nur Schlagzeile" {
		t.Errorf("headline = %v", st.v)
	}
	r.poll(t)
	if n := r.f.hitCount("/warnings/w.json"); n != 2 {
		t.Errorf("failed detail not retried: %d", n)
	}
	r.f.mu.Lock()
	delete(r.f.detailErr, "w")
	r.f.mu.Unlock()
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyDescription)); st.v["value"] == "" {
		t.Errorf("description not filled after recovery")
	}
}

func TestETag(t *testing.T) {
	r := newRig(t, nil)
	r.f.etag[arsA] = `"v1"`
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Alert", "T", "h"))
	r.poll(t)
	r.poll(t)
	r.poll(t)
	if n := r.f.hitCount("/warnings/w.json"); n != 1 {
		t.Errorf("detail fetches = %d", n)
	}
	if st, _ := r.out.last(capID(arsA, keyCount)); st.v["value"] != float64(1) {
		t.Errorf("count after 304 = %v", st.v)
	}
	// Changed content has a new ETag.
	r.f.mu.Lock()
	r.f.etag[arsA] = `"v2"`
	r.f.mu.Unlock()
	r.f.setDash(arsA)
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyCount)); st.v["value"] != float64(0) {
		t.Errorf("count after change = %v", st.v)
	}
}

func TestMinPollGap(t *testing.T) {
	r := newRig(t, nil)
	r.m.round(t.Context())
	r.now = r.now.Add(10 * time.Second)
	r.m.round(t.Context())
	r.m.round(t.Context())
	if n := r.f.hitCount("/dashboard/" + arsA + ".json"); n != 1 {
		t.Errorf("polled %d times within the minimum gap", n)
	}
	r.now = r.now.Add(minPollGap)
	r.m.round(t.Context())
	if n := r.f.hitCount("/dashboard/" + arsA + ".json"); n != 2 {
		t.Errorf("polls = %d", n)
	}
}

func TestMultipleRegions(t *testing.T) {
	r := newRig(t, nil, arsA, arsB)
	r.poll(t)
	r.f.setDash(arsA, r.f.item("a", "MOWAS", "Minor", "Alert", "A", "1"))
	r.f.setDash(arsB, r.f.item("b", "DWD", "Severe", "Alert", "B", "1"))
	r.poll(t)
	if len(r.out.devices) != 2 || r.out.devices[0].ExternalID != arsA || r.out.devices[1].ExternalID != arsB {
		t.Fatalf("devices = %v", r.out.devices)
	}
	ea, eb := r.out.events(arsA), r.out.events(arsB)
	if len(ea) != 1 || ea[0]["id"] != "a" || len(eb) != 1 || eb[0]["id"] != "b" || eb[0]["region"] != arsB {
		t.Errorf("events a=%v b=%v", ea, eb)
	}
	if st, _ := r.out.last(capID(arsA, keyHighest)); st.v["value"] != "minor" {
		t.Errorf("a highest = %v", st.v)
	}
	if st, _ := r.out.last(capID(arsB, keyHighest)); st.v["value"] != "severe" {
		t.Errorf("b highest = %v", st.v)
	}
}

func TestFilterChangeIsQuiet(t *testing.T) {
	r := newRig(t, func(c *config) { c.MinSeverity = "severe" })
	r.f.setDash(arsA, r.f.item("a", "MOWAS", "Minor", "Alert", "A", "1"), r.f.item("b", "MOWAS", "Severe", "Alert", "B", "1"))
	r.poll(t)
	r.cfg.MinSeverity = "minor"
	r.build(true)
	r.poll(t)
	if n := len(r.out.events(arsA)); n != 0 {
		t.Errorf("a changed filter fired %d events for existing warnings", n)
	}
	if st, _ := r.out.last(capID(arsA, keyCount)); st.v["value"] != float64(2) {
		t.Errorf("count = %v", st.v)
	}
}

func TestFailureHandling(t *testing.T) {
	r := newRig(t, nil)
	r.f.setDash(arsA, r.f.item("w", "MOWAS", "Minor", "Alert", "T", "h"))
	r.poll(t)
	r.f.mu.Lock()
	r.f.dashErr = 500
	r.f.mu.Unlock()
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyActive)); st.avail != pluginsdk.Available {
		t.Error("one failed poll must keep the values")
	}
	r.poll(t)
	r.poll(t)
	for _, k := range capKeys {
		if st, _ := r.out.last(capID(arsA, k)); st.avail != pluginsdk.Unavailable || st.reason != pluginsdk.ReasonNoResponse {
			t.Errorf("%s not unavailable after three failures: %+v", k, st)
		}
	}
	if w := r.out.warns(); len(w) != 1 {
		t.Errorf("one warning per state change expected, got %v", w)
	}
	r.f.mu.Lock()
	r.f.dashErr = 0
	r.f.mu.Unlock()
	r.poll(t)
	if st, _ := r.out.last(capID(arsA, keyActive)); st.avail != pluginsdk.Available || st.v["on"] != true {
		t.Errorf("not recovered: %+v", st)
	}
	if st, _ := r.out.last(capID(arsA, keyEvent)); st.avail != pluginsdk.Available || !st.nilV {
		t.Errorf("event capability after recovery: %+v", st)
	}
	if n := len(r.out.events(arsA)); n != 0 {
		t.Errorf("recovery fired %d events", n)
	}
}

func TestUnknownRegion404Hint(t *testing.T) {
	r := newRig(t, nil)
	r.f.mu.Lock()
	delete(r.f.dash, arsA)
	r.f.mu.Unlock()
	r.poll(t)
	if w := r.out.warns(); len(w) != 1 || !strings.Contains(w[0], "HTTP 404") || !strings.Contains(w[0], "regional key") {
		t.Errorf("warns = %v", w)
	}
}

func TestClientHardening(t *testing.T) {
	// null / garbage / oversize / foreign redirect.
	var body string
	var other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dashboard/redirect.json" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := newClient(srv.URL)
	ctx := context.Background()
	for _, b := range []string{"null", "", "{", `"x"`} {
		body = b
		if _, _, _, err := c.dashboard(ctx, arsA, validators{}); !errors.Is(err, errInvalidReply) {
			t.Errorf("body %q: err = %v", b, err)
		}
	}
	body = "[" + strings.Repeat(" ", maxResponse) + "]"
	if _, _, _, err := c.dashboard(ctx, arsA, validators{}); !errors.Is(err, errTooLarge) {
		t.Errorf("oversize: %v", err)
	}
	var se *statusError
	if _, _, _, err := c.dashboard(ctx, "redirect", validators{}); !errors.As(err, &se) || se.code != 302 {
		t.Errorf("foreign redirect followed: %v", err)
	}
	body = "[]"
	if items, _, _, err := c.dashboard(ctx, arsA, validators{}); err != nil || len(items) != 0 {
		t.Errorf("empty list: %v %v", items, err)
	}
	if _, err := c.detail(ctx, "../../x"); err == nil {
		t.Error("path traversal ID accepted")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := c.dashboard(cctx, arsA, validators{}); err == nil {
		t.Error("cancelled context ignored")
	}
}

func TestCleanTextAndTruncate(t *testing.T) {
	if got := cleanText("<p>Eins</p><p>Zwei<br />drei&nbsp;&amp; vier</p>  \n\n\n\nEnde"); got != "Eins\nZwei\ndrei & vier\n\nEnde" {
		t.Errorf("cleanText = %q", got)
	}
	long := strings.Repeat("ä", 300)
	if got := truncate(long, 255); len([]rune(got)) != 255 || !strings.HasSuffix(got, "…") {
		t.Errorf("truncate = %d runes", len([]rune(got)))
	}
	if truncate("kurz", 255) != "kurz" {
		t.Error("short text changed")
	}
}

func TestLongTextCarriesFullText(t *testing.T) {
	r := newRig(t, nil)
	it := r.f.item("w", "MOWAS", "Minor", "Alert", "T", "h")
	r.f.mu.Lock()
	r.f.details["w"]["info"].([]map[string]any)[0]["description"] = strings.Repeat("x", 400)
	r.f.mu.Unlock()
	r.f.setDash(arsA, it)
	r.poll(t)
	st, _ := r.out.last(capID(arsA, keyDescription))
	if len([]rune(st.v["value"].(string))) != maxStateText || len(st.v["full"].(string)) != 400 {
		t.Errorf("description state: value %d full %v", len(st.v["value"].(string)), len(st.v["full"].(string)))
	}
}

func TestNames(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"", "de"}, {"de", "de"}, {"DE-de", "de"}, {"en", "en"}, {"en_US", "en"}, {"fr", "de"}} {
		if got := normalizeLocale(tc.in); got != tc.want {
			t.Errorf("normalizeLocale(%q) = %q", tc.in, got)
		}
	}
	if text("de", "active") != "Warnung aktiv" || text("en", "active") != "Warning active" ||
		text("de", "count") != "Anzahl Warnungen" || text("en", "count") != "Active warnings" ||
		text("de", "highest") != "Höchste Warnstufe" || text("en", "highest") != "Highest severity" ||
		text("de", "event") != "Neue Warnung" || text("en", "event") != "New warning" {
		t.Error("names differ from the brief")
	}
	for k := range textDE {
		if textEN[k] == "" || textDE[k] == "" {
			t.Errorf("name %q missing in a language", k)
		}
	}
	for _, loc := range []string{"de", "en"} {
		m := &monitor{locale: loc}
		d := m.device(arsA)
		if d.ExternalID != arsA || d.Name != "NINA München" {
			t.Errorf("device = %+v", d)
		}
		types := map[string]string{}
		for _, c := range d.Capabilities {
			if c.Name == "" || c.ExternalID != capID(arsA, c.Key) {
				t.Errorf("%s: capability %+v", loc, c)
			}
			types[c.Key] = c.Type
			if c.Key == keyHighest {
				labels := c.Attributes["value_labels"].(map[string]string)
				if labels["none"] == "" || labels["extreme"] == "" {
					t.Errorf("value_labels = %v", labels)
				}
			}
		}
		want := map[string]string{keyActive: "binary_sensor", keyCount: "sensor", keyHighest: "sensor", keyHeadline: "sensor",
			keyDescription: "sensor", keyInstruction: "sensor", keySender: "sensor", keyStart: "sensor", keyEnd: "sensor", keyEvent: "event"}
		for k, ty := range want {
			if types[k] != ty {
				t.Errorf("%s type = %q, want %q", k, types[k], ty)
			}
		}
	}
	if text("en", "severe") != "Severe" || text("de", "severe") != "Schwer" {
		t.Error("severity labels")
	}
}

func TestHandlerLifecycle(t *testing.T) {
	f := newFake(t)
	f.setDash(arsA, f.item("w", "MOWAS", "Minor", "Alert", "T", "h"))
	out := &fakeSink{}
	dir := t.TempDir()
	h := &handler{base: f.srv.URL, dataDir: &dir, manual: true}
	ctx := context.Background()
	if err := h.start(ctx, out, json.RawMessage(`{"regions":["09162"]}`)); err != nil {
		t.Fatal(err)
	}
	h.mon.round(ctx)
	if len(out.devices) != 1 {
		t.Fatalf("devices = %d", len(out.devices))
	}
	if err := h.ConfigChanged(ctx, json.RawMessage(`{"regions":["nope"]}`)); err == nil {
		t.Error("invalid config accepted")
	}
	if st, _ := out.last(capID(arsA, keyActive)); st.avail != pluginsdk.Unavailable || st.reason != "not_configured" {
		t.Errorf("after invalid config: %+v", st)
	}
	b, err := h.Action(ctx, "status", nil)
	if err != nil || !strings.Contains(string(b), `"configured":false`) {
		t.Errorf("status = %s %v", b, err)
	}
	if err := h.ConfigChanged(ctx, json.RawMessage(`{"regions":["09162"],"min_severity":"severe"}`)); err != nil {
		t.Fatal(err)
	}
	h.mon.round(ctx)
	if st, _ := out.last(capID(arsA, keyCount)); st.v["value"] != float64(0) {
		t.Errorf("count with severe filter = %v", st.v)
	}
	if _, err := h.Action(ctx, "refresh", nil); err != nil {
		t.Error(err)
	}
	if _, err := h.Action(ctx, "nope", nil); err == nil {
		t.Error("unknown action accepted")
	}
	if err := h.Command(ctx, "x", "turn_on", nil); err == nil {
		t.Error("command accepted")
	}
	if err := h.start(ctx, &fakeSink{}, json.RawMessage(`{}`)); err != nil {
		t.Errorf("unconfigured start must not fail: %v", err)
	}
}
