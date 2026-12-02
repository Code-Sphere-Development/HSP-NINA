package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func readTexts(t *testing.T, lang string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("plugin", "i18n", lang+".json"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The core validates the manifest (make check runs market pack); this checks
// what it does not: the declared pages and actions match the code and every
// text the page uses exists in both languages.
func TestPluginFiles(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	y := string(raw)
	for _, want := range []string{"version: 0.2.1", "script: ui/nina-page.js", "element: nina-page", "element: nina-add-page",
		"add_device:", "page: add", "mdi:alert-outline", "Ort für NINA-Warnungen hinzufügen", "Add a place for NINA warnings"} {
		if !strings.Contains(y, want) {
			t.Errorf("plugin.yaml lacks %q", want)
		}
	}
	for _, a := range []string{"status", "refresh", "list", "search", "add", "remove"} {
		if !strings.Contains(y, "{id: "+a+", min: admin}") {
			t.Errorf("action %s not declared admin-only", a)
		}
	}
	js, err := os.ReadFile(filepath.Join("plugin", "ui", "nina-page.js"))
	if err != nil {
		t.Fatal(err)
	}
	de, en := readTexts(t, "de"), readTexts(t, "en")
	keys := regexp.MustCompile("tr\\('(nina\\.[a-z_.]+)'").FindAllStringSubmatch(string(js), -1)
	if len(keys) < 10 {
		t.Fatalf("found only %d text keys in the page", len(keys))
	}
	for _, k := range keys {
		if de[k[1]] == "" || en[k[1]] == "" {
			t.Errorf("text %s missing in a language", k[1])
		}
	}
	for _, code := range []string{"invalid_args", "unknown_region", "duplicate", "too_many", "storage_failed", "in_config", "not_found", "not_configured"} {
		if de["nina.err."+code] == "" || en["nina.err."+code] == "" {
			t.Errorf("error text %s missing", code)
		}
	}
	for _, src := range []string{"ui", "config"} {
		if de["nina.ui.source."+src] == "" || en["nina.ui.source."+src] == "" {
			t.Errorf("source text %s missing", src)
		}
	}
	// Sandboxed pages: no form submit, actions only through the core's bridge,
	// the only fetch is the translation fallback.
	src := string(js)
	if strings.Contains(src, "<form") || strings.Contains(src, "'form'") || strings.Contains(src, `"submit"`) || strings.Contains(src, "'submit'") {
		t.Error("the page must not rely on a form submit")
	}
	if n := strings.Count(src, "fetch("); n != 1 || !strings.Contains(src, "/config-schema") {
		t.Errorf("fetch( used %d times; only the config-schema fallback is allowed", n)
	}
	if !strings.Contains(src, "window.smarthome.pluginAction(") || strings.Index(src, "coreT('nina.ui.title')") > strings.Index(src, "await fetch(") {
		t.Error("actions must use pluginAction and t() must be tried before the fetch")
	}
	sc, _ := os.ReadFile(filepath.Join("plugin", "schema.json"))
	if strings.Contains(string(sc), `"required"`) {
		t.Error("regions must be optional in the schema")
	}
	if !strings.Contains(de["nina.config.regions"], "Gerät hinzufügen") || !strings.Contains(en["nina.config.regions"], "Add device") {
		t.Error("the regions description must point to \"Gerät hinzufügen\"")
	}
}
