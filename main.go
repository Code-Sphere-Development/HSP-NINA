// Command plugin-nina brings the official German public warnings of NINA
// (BBK: MoWaS, DWD, LHP, police, KATWARN, BIWAPP) into HomeSphere: one device
// per region (see plugin/plugin.yaml and README.md).
package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct {
	mu         sync.Mutex
	out        sink
	ctx        context.Context
	cfg        config
	configured bool
	mon        *monitor
	stop       context.CancelFunc // of the polling loop
	refresh    chan struct{}      // asks the loop to poll now
	locale     string             // system language from Welcome ("" means German)
	store      *store
	user       userRegions // regions added in the UI
	userList   []string
	lastErr    string

	// Seams (zero values select the real ones).
	base    string // API base instead of apiBase
	dataDir *string
	manual  bool // no polling loop: tests call round themselves
	now     func() time.Time
}

func main() { pluginsdk.Run("nina", &handler{}) }

func (h *handler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, raw json.RawMessage) error {
	h.mu.Lock()
	h.locale = c.Locale()
	h.mu.Unlock()
	return h.start(ctx, c, raw)
}

// start returns at once; the first poll happens in the background, so the
// plugin is Ready even while NINA is unreachable.
func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	h.mu.Lock()
	h.out, h.ctx = out, ctx
	dir := os.Getenv(pluginsdk.EnvData)
	if h.dataDir != nil {
		dir = *h.dataDir
	}
	h.store = loadStore(dir, h.clock(), func(msg string) { out.Logf("warn", "%s", msg) })
	h.user = userRegions{dir: dir}
	list, skipped, uerr := h.user.load()
	switch {
	case uerr != nil:
		out.Logf("warn", "reading the regions added in the UI failed: %v", uerr)
	case skipped > 0:
		out.Logf("warn", "%d invalid or repeated entries in %s were skipped", skipped, userRegionsFile)
	}
	h.userList = list
	if dir == "" {
		out.Logf("warn", "no data directory: announced warnings are not kept across restarts, the first poll after a start announces nothing")
	}
	h.mu.Unlock()
	cfg, err := parseConfig(raw)
	if err != nil {
		out.Logf("warn", "NINA plugin not configured: %v", err)
		return nil
	}
	h.begin(cfg)
	return nil
}

// begin (re)starts polling.
func (h *handler) begin(cfg config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stop != nil {
		h.stop()
	}
	h.lastErr = ""
	changed := h.configured && !h.cfg.sameFilters(cfg)
	h.cfg, h.configured = cfg, true
	base := h.base
	if base == "" {
		base = apiBase
	}
	eff := cfg
	eff.Regions = mergeRegions(cfg.Regions, h.userList)
	h.mon = newMonitor(newClient(base), h.out, eff, h.locale, h.store, h.clock, changed)
	h.mon.announce()
	h.refresh = make(chan struct{}, 1)
	if h.manual {
		return
	}
	rctx, cancel := context.WithCancel(h.ctx)
	h.stop = cancel
	go h.run(rctx, h.mon, h.refresh, cfg.pollEvery())
}

// run polls until ctx ends, every `every` or when asked (a request is
// honoured at most once per minPollGap per region, see monitor.round).
func (h *handler) run(ctx context.Context, m *monitor, refresh <-chan struct{}, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		m.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-refresh:
		}
	}
}

// unconfigure stops polling; the capabilities become unavailable.
func (h *handler) unconfigure() {
	h.mu.Lock()
	if h.stop != nil {
		h.stop()
		h.stop = nil
	}
	m := h.mon
	h.mon, h.configured = nil, false
	h.mu.Unlock()
	if m != nil {
		for _, r := range m.snapshot() {
			for _, k := range capKeys {
				m.send(r, k, pluginsdk.Unavailable, "not_configured", nil)
			}
		}
	}
}

// ConfigChanged applies a new configuration.
func (h *handler) ConfigChanged(_ context.Context, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		h.mu.Lock()
		h.lastErr = err.Error()
		h.mu.Unlock()
		h.unconfigure()
		return err
	}
	h.mu.Lock()
	same := h.configured && h.cfg.equal(cfg)
	h.mu.Unlock()
	if !same {
		h.begin(cfg)
	}
	return nil
}

func (h *handler) Command(_ context.Context, extCapID, _ string, _ map[string]any) error {
	return pluginsdk.Errorf("invalid_args", "capability %q takes no commands", extCapID)
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the NINA plugin has no snapshots")
}

func (h *handler) Action(_ context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	var (
		res any
		err error
	)
	switch action {
	case "status":
		res = h.status()
	case "list":
		res = h.actionList()
	case "search":
		res, err = h.actionSearch(payload)
	case "add":
		res, err = h.actionAdd(payload)
	case "remove":
		res, err = h.actionRemove(payload)
	case "refresh":
		h.mu.Lock()
		ch, configured := h.refresh, h.configured
		h.mu.Unlock()
		if configured {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		res = map[string]any{"requested": configured}
	default:
		return nil, pluginsdk.Errorf("unknown_action", "unknown action %q", action)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// status is {configured, regions: [...], last_error}.
func (h *handler) status() map[string]any {
	h.mu.Lock()
	m, configured, lastErr := h.mon, h.configured, h.lastErr
	h.mu.Unlock()
	st := map[string]any{"configured": configured, "regions": []map[string]any{}, "config_error": lastErr}
	if m != nil {
		st["regions"] = m.status()
	}
	return st
}
