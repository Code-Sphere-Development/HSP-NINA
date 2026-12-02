package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const (
	arsA = "091620000000"
	arsB = "053150000000"
)

// fakeSink records what the plugin reports.
type fakeSink struct {
	mu      sync.Mutex
	devices []pluginsdk.Device
	removed []string
	states  []rec
	logs    []string
}

type rec struct {
	id     string
	avail  pluginsdk.Availability
	reason string
	v      map[string]any
	nilV   bool
}

func (s *fakeSink) UpsertDevice(d pluginsdk.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices = append(s.devices, d)
	return nil
}

func (s *fakeSink) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, id)
	return nil
}

func (s *fakeSink) StateWithReason(id string, a pluginsdk.Availability, reason string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := rec{id: id, avail: a, reason: reason}
	if v == nil {
		r.nilV = true
	} else {
		b, _ := json.Marshal(v)
		_ = json.Unmarshal(b, &r.v)
	}
	s.states = append(s.states, r)
	return nil
}

func (s *fakeSink) Logf(level, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, level+": "+fmt.Sprintf(format, args...))
}

// last is the latest state of a capability (ok false if none).
func (s *fakeSink) last(id string) (rec, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.states) - 1; i >= 0; i-- {
		if s.states[i].id == id {
			return s.states[i], true
		}
	}
	return rec{}, false
}

// events are the occurrences reported for the event capability of ars.
func (s *fakeSink) events(ars string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, r := range s.states {
		if r.id == capID(ars, keyEvent) && r.v != nil {
			out = append(out, r.v)
		}
	}
	return out
}

func (s *fakeSink) warns() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, l := range s.logs {
		if strings.HasPrefix(l, "warn") {
			out = append(out, l)
		}
	}
	return out
}

// fakeNINA serves dashboards and details shaped like the OpenAPI examples
// of bund.dev.
type fakeNINA struct {
	mu        sync.Mutex
	dash      map[string][]map[string]any // ars → items
	details   map[string]map[string]any   // id → detail
	etag      map[string]string
	hits      map[string]int
	detailErr map[string]int // id → status
	dashErr   int
	srv       *httptest.Server
}

func newFake(t *testing.T) *fakeNINA {
	f := &fakeNINA{dash: map[string][]map[string]any{}, details: map[string]map[string]any{},
		etag: map[string]string{}, hits: map[string]int{}, detailErr: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeNINA) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[r.URL.Path]++
	switch {
	case strings.HasPrefix(r.URL.Path, "/dashboard/"):
		ars := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/dashboard/"), ".json")
		if f.dashErr != 0 {
			http.Error(w, "x", f.dashErr)
			return
		}
		items, ok := f.dash[ars]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if e := f.etag[ars]; e != "" {
			if r.Header.Get("If-None-Match") == e {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", e)
		}
		_ = json.NewEncoder(w).Encode(items)
	case strings.HasPrefix(r.URL.Path, "/warnings/"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/warnings/"), ".json")
		if c := f.detailErr[id]; c != 0 {
			http.Error(w, "x", c)
			return
		}
		d, ok := f.details[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(d)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeNINA) hitCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fakeNINA) setDash(ars string, items ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if items == nil {
		items = []map[string]any{}
	}
	f.dash[ars] = items
}

// item builds a dashboard entry and registers its detail.
func (f *fakeNINA) item(id, provider, severity, msgType, headline, hash string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.details[id] = map[string]any{"identifier": id, "sender": "CAP@" + strings.ToLower(provider) + ".de",
		"sent": "2026-12-01T10:00:00+01:00", "msgType": msgType,
		"info": []map[string]any{{"event": "Sonderfall", "severity": severity, "senderName": "Leitstelle Musterstadt",
			"headline": headline, "description": "Es ist etwas passiert<br/>Weitere &amp; Informationen",
			"instruction": "Fenster schließen.", "expires": "2026-12-02T10:00:00+01:00",
			"onset": "2026-12-01T10:05:00+01:00"}}}
	return map[string]any{"id": id, "payload": map[string]any{"version": 2, "type": "ALERT", "id": id, "hash": hash,
		"data": map[string]any{"headline": headline, "provider": provider, "severity": severity, "msgType": msgType,
			"transKeys": map[string]any{"event": "BBK-EVC-040"}, "area": map[string]any{"type": "ZGEM", "data": "1+11057100001"}}},
		"i18nTitle": map[string]any{"de": headline}, "sent": "2026-12-01T10:00:00+01:00"}
}

// rig is a monitor wired to a fake API and sink.
type rig struct {
	f   *fakeNINA
	out *fakeSink
	m   *monitor
	st  *store
	cfg config
	now time.Time
}

func newRig(t *testing.T, mut func(*config), regions ...string) *rig {
	t.Helper()
	if len(regions) == 0 {
		regions = []string{arsA}
	}
	f := newFake(t)
	for _, r := range regions {
		f.setDash(r)
	}
	cfg := config{Regions: regions, PollMinutes: 5, MinSeverity: "minor", IncludeDWD: true, IgnoreAllClear: true}
	if mut != nil {
		mut(&cfg)
	}
	rg := &rig{f: f, out: &fakeSink{}, cfg: cfg, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	rg.st = loadStore("", rg.now, func(string) {})
	rg.build(false)
	return rg
}

func (r *rig) build(filtersChanged bool) {
	r.m = newMonitor(newClient(r.f.srv.URL), r.out, r.cfg, "de", r.st, func() time.Time { return r.now }, filtersChanged)
	r.m.announce()
}

// poll advances the clock past the minimum gap and polls everything.
func (r *rig) poll(t *testing.T) {
	t.Helper()
	r.now = r.now.Add(2 * time.Minute)
	r.m.round(t.Context())
}

func ids(ws []map[string]any) []string {
	var out []string
	for _, w := range ws {
		out = append(out, fmt.Sprint(w["id"]))
	}
	sort.Strings(out)
	return out
}
