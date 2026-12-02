package main

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// failuresBeforeUnavailable: a single failed poll keeps the last values;
// the third in a row makes the capabilities unavailable.
const failuresBeforeUnavailable = 3

// capability keys of a region device.
const (
	keyActive      = "active"
	keyCount       = "count"
	keyHighest     = "highest_severity"
	keyHeadline    = "headline"
	keyDescription = "description"
	keyInstruction = "instruction"
	keySender      = "sender"
	keyStart       = "start"
	keyEnd         = "end"
	keyEvent       = "new_warning"
)

var capKeys = []string{keyActive, keyCount, keyHighest, keyHeadline, keyDescription, keyInstruction, keySender, keyStart, keyEnd, keyEvent}

func capID(ars, key string) string { return ars + "-" + key }

// sink is what the monitor reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	RemoveDevice(extID string) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

type cachedDetail struct {
	hash string
	w    warning
}

// region is the polling state of one ARS.
type region struct {
	ars     string
	valid   validators
	details map[string]cachedDetail
	// quiet: the next successful poll announces nothing (first poll of a
	// region, or changed filters).
	quiet    bool
	fails    int
	down     bool
	lastErr  string
	lastPoll time.Time
	active   int
	removed  bool              // guarded by monitor.mu
	reported map[string]string // capability → last report, to send changes only
}

// monitor polls the regions and reports devices, states and events.
type monitor struct {
	cl     *client
	out    sink
	cfg    config
	locale string
	store  *store
	now    func() time.Time

	mu      sync.Mutex // guards the regions slice and the fields of regions read by status
	regions []*region
}

func newMonitor(cl *client, out sink, cfg config, locale string, st *store, now func() time.Time, filtersChanged bool) *monitor {
	m := &monitor{cl: cl, out: out, cfg: cfg, locale: normalizeLocale(locale), store: st, now: now}
	for _, ars := range cfg.Regions {
		m.regions = append(m.regions, m.newRegion(ars, filtersChanged))
	}
	st.prune(cfg.Regions, now())
	return m
}

func (m *monitor) newRegion(ars string, filtersChanged bool) *region {
	return &region{ars: ars, details: map[string]cachedDetail{}, quiet: filtersChanged || !m.store.known(ars),
		reported: map[string]string{}}
}

// snapshot is the current list of regions.
func (m *monitor) snapshot() []*region {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*region(nil), m.regions...)
}

func (m *monitor) watches(ars string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.regions {
		if r.ars == ars {
			return true
		}
	}
	return false
}

func (m *monitor) isRemoved(r *region) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return r.removed
}

// addRegion starts watching ars and reports its device at once; the first
// poll of a new region announces nothing. False if it is already watched.
func (m *monitor) addRegion(ars string) bool {
	m.mu.Lock()
	for _, r := range m.regions {
		if r.ars == ars {
			m.mu.Unlock()
			return false
		}
	}
	r := m.newRegion(ars, false)
	m.regions = append(m.regions, r)
	m.mu.Unlock()
	if err := m.out.UpsertDevice(m.device(ars)); err != nil {
		m.out.Logf("warn", "reporting the device of region %s failed: %v", ars, err)
	}
	return true
}

// removeRegion stops watching ars and removes its device and its
// remembered warnings. False if it was not watched.
func (m *monitor) removeRegion(ars string) bool {
	m.mu.Lock()
	found := false
	for i, r := range m.regions {
		if r.ars == ars {
			r.removed = true
			m.regions = append(m.regions[:i:i], m.regions[i+1:]...)
			found = true
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return false
	}
	if err := m.out.RemoveDevice(ars); err != nil {
		m.out.Logf("warn", "removing the device of region %s failed: %v", ars, err)
	}
	m.store.forget(ars)
	return true
}

func (m *monitor) device(ars string) pluginsdk.Device {
	l := m.locale
	labels := map[string]string{}
	for _, k := range []string{"none", "minor", "moderate", "severe", "extreme"} {
		labels[k] = text(l, k)
	}
	sensor := func(key string, hint string) pluginsdk.Capability {
		return pluginsdk.Capability{ExternalID: capID(ars, key), Key: key, Name: text(l, trKey(key)), Type: pluginsdk.TypeSensor, DisplayHint: hint}
	}
	highest := sensor(keyHighest, "")
	highest.Attributes = map[string]any{"value_labels": labels}
	count := sensor(keyCount, "")
	d := pluginsdk.Device{ExternalID: ars, Name: regionName(ars), Manufacturer: "BBK", Model: "NINA",
		Identifiers: []pluginsdk.Identifier{{Kind: "name", Value: "nina-" + ars}}}
	d.Capabilities = []pluginsdk.Capability{
		{ExternalID: capID(ars, keyActive), Key: keyActive, Name: text(l, "active"), Type: pluginsdk.TypeBinarySensor},
		count, highest,
		sensor(keyHeadline, ""), sensor(keyDescription, ""), sensor(keyInstruction, ""), sensor(keySender, ""),
		sensor(keyStart, "timestamp"), sensor(keyEnd, "timestamp"),
		{ExternalID: capID(ars, keyEvent), Key: keyEvent, Name: text(l, "event"), Type: pluginsdk.TypeEvent,
			Attributes: map[string]any{"events": []string{"minor", "moderate", "severe", "extreme"}}},
	}
	return d
}

// trKey maps a capability key to its name key.
func trKey(key string) string {
	switch key {
	case keyHighest:
		return "highest"
	case keyEvent:
		return "event"
	}
	return key
}

// announce reports the devices.
func (m *monitor) announce() {
	for _, r := range m.snapshot() {
		if err := m.out.UpsertDevice(m.device(r.ars)); err != nil {
			m.out.Logf("warn", "reporting the device of region %s failed: %v", r.ars, err)
		}
	}
}

// send reports a state if it differs from the last one reported.
func (m *monitor) send(r *region, key string, avail pluginsdk.Availability, reason string, v any) {
	if m.isRemoved(r) {
		return
	}
	b, _ := json.Marshal(v)
	sig := string(avail) + "|" + reason + "|" + string(b)
	if r.reported[key] == sig {
		return
	}
	if err := m.out.StateWithReason(capID(r.ars, key), avail, reason, v); err != nil {
		return // not remembered: tried again next time
	}
	r.reported[key] = sig
}

// round polls every region once (a region is not asked more often than
// minPollGap).
func (m *monitor) round(ctx context.Context) {
	for _, r := range m.snapshot() {
		if ctx.Err() != nil || m.isRemoved(r) {
			return
		}
		if !r.lastPoll.IsZero() && m.now().Sub(r.lastPoll) < minPollGap {
			continue
		}
		r.lastPoll = m.now()
		m.pollRegion(ctx, r)
	}
	if err := m.store.save(); err != nil {
		m.out.Logf("warn", "saving the announced warnings failed: %v", err)
	}
}

func (m *monitor) pollRegion(ctx context.Context, r *region) {
	rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	items, valid, notModified, err := m.cl.dashboard(rctx, r.ars, r.valid)
	if err != nil {
		m.fail(ctx, r, err)
		return
	}
	if notModified {
		m.recovered(r)
		return
	}
	var active []warning
	keep := map[string]bool{}
	for _, it := range items {
		if it.ID == "" || !m.cfg.wanted(it) {
			continue
		}
		w := fromDash(it)
		if c, ok := r.details[it.ID]; ok && c.hash == w.Hash {
			active = append(active, c.w)
			keep[it.ID] = true
			continue
		}
		d, derr := m.cl.detail(rctx, it.ID)
		if derr != nil {
			// The headline of the dashboard is enough to announce; the
			// details are not cached, so the next poll asks again.
			if ctx.Err() != nil {
				return
			}
			m.out.Logf("warn", "details of warning %s unavailable: %v", it.ID, derr)
			active = append(active, w)
			continue
		}
		w = w.withDetail(d)
		r.details[it.ID] = cachedDetail{hash: w.Hash, w: w}
		keep[it.ID] = true
		active = append(active, w)
	}
	for id := range r.details {
		if !keep[id] {
			delete(r.details, id)
		}
	}
	r.valid = valid // only after a complete, successful poll
	sortWarnings(active)
	m.recovered(r)
	m.events(r, active)
	m.report(r, active)
}

// events announces warnings that are new, or whose severity rose, in the
// order they were sent. The first poll of a region only remembers.
func (m *monitor) events(r *region, active []warning) {
	if m.isRemoved(r) {
		return
	}
	now := m.now()
	m.store.touch(r.ars)
	byAge := append([]warning(nil), active...)
	sortBySent(byAge)
	for _, w := range byAge {
		rank := severityRank(w.Severity)
		prev, seen := m.store.get(r.ars, w.ID)
		fire := !r.quiet && (!seen || rank > prev.Rank)
		if seen && rank < prev.Rank {
			rank = prev.Rank // a drop is not announced again when it rises back
		}
		m.store.mark(r.ars, w.ID, rank, now)
		if fire {
			m.fire(r, w)
		}
	}
	r.quiet = false
}

func (m *monitor) fire(r *region, w warning) {
	if m.isRemoved(r) {
		return
	}
	st := map[string]any{"event": w.Severity, "seq": m.store.nextSeq(), "id": w.ID, "headline": w.Headline,
		"severity": w.Severity, "provider": w.Provider, "region": r.ars}
	// Not through send: every occurrence counts, even an identical one.
	if err := m.out.StateWithReason(capID(r.ars, keyEvent), pluginsdk.Available, "", st); err != nil {
		m.out.Logf("warn", "reporting the new warning failed: %v", err)
	}
}

// report sends the states of a region.
func (m *monitor) report(r *region, active []warning) {
	m.mu.Lock()
	r.active = len(active)
	m.mu.Unlock()
	list := make([]map[string]any, 0, len(active))
	for _, w := range active {
		list = append(list, map[string]any{"id": w.ID, "headline": w.Headline, "severity": w.Severity,
			"sent": timeValue(w.Sent), "expires": timeValue(w.Expires), "provider": w.Provider})
	}
	var top warning
	highest := "none"
	if len(active) > 0 {
		top = active[0]
		highest = top.Severity
	}
	av := pluginsdk.Available
	m.send(r, keyActive, av, "", map[string]any{"on": len(active) > 0})
	m.send(r, keyCount, av, "", map[string]any{"value": len(active), "warnings": list})
	m.send(r, keyHighest, av, "", map[string]any{"value": highest})
	m.send(r, keyHeadline, av, "", longText(top.Headline))
	m.send(r, keyDescription, av, "", longText(top.Description))
	m.send(r, keyInstruction, av, "", longText(top.Instruction))
	m.send(r, keySender, av, "", longText(top.Sender))
	m.send(r, keyStart, av, "", map[string]any{"value": timeValue(top.Start)})
	m.send(r, keyEnd, av, "", map[string]any{"value": timeValue(top.Expires)})
	// The event keeps its last occurrence; reporting only availability
	// (no state) never fires one.
	m.send(r, keyEvent, av, "", nil)
}

// longText is a text sensor value: truncated, with the full text beside it
// when it was cut.
func longText(s string) map[string]any {
	v := map[string]any{"value": truncate(s, maxStateText)}
	if v["value"] != s {
		v["full"] = s
	}
	return v
}

func timeValue(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.RFC3339)
}

// fail counts a failed poll (one log line per change of the state, not per
// poll).
func (m *monitor) fail(ctx context.Context, r *region, err error) {
	if ctx.Err() != nil {
		return
	}
	msg := err.Error()
	var se *statusError
	if errors.As(err, &se) && se.code == 404 {
		msg += " (is the regional key correct?)"
	}
	m.mu.Lock()
	r.fails++
	changed := r.lastErr != msg || r.fails == 1
	r.lastErr = msg
	n := r.fails
	m.mu.Unlock()
	if changed {
		m.out.Logf("warn", "polling NINA for region %s failed: %s", r.ars, msg)
	}
	if n >= failuresBeforeUnavailable && !r.down {
		r.down = true
		for _, k := range capKeys {
			m.send(r, k, pluginsdk.Unavailable, pluginsdk.ReasonNoResponse, nil)
		}
	}
}

// recovered ends a failure streak.
func (m *monitor) recovered(r *region) {
	m.mu.Lock()
	was := r.lastErr
	r.fails, r.lastErr = 0, ""
	m.mu.Unlock()
	if was != "" {
		m.out.Logf("info", "NINA is reachable again for region %s", r.ars)
	}
	if r.down {
		r.down = false
		r.reported = map[string]string{} // everything is reported again
	}
}

// status is the answer of the status action.
func (m *monitor) status() []map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []map[string]any
	for _, r := range m.regions {
		out = append(out, map[string]any{"region": r.ars, "name": displayName(r.ars), "active": r.active, "last_error": r.lastErr,
			"polled": !r.lastPoll.IsZero(), "last_poll": timeValue(r.lastPoll), "failures": strconv.Itoa(r.fails)})
	}
	return out
}
