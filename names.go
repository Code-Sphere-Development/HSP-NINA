package main

import "strings"

// defaultLocale is used when the core sends no or an unknown language.
const defaultLocale = "de"

// normalizeLocale reduces the system language sent by the core ("de", "en",
// perhaps "de-DE") to a supported one; anything else becomes "de".
func normalizeLocale(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if l == "de" || l == "en" {
		return l
	}
	return defaultLocale
}

var textDE = map[string]string{
	"active": "Warnung aktiv", "count": "Anzahl Warnungen", "highest": "Höchste Warnstufe",
	"headline": "Warnung: Überschrift", "description": "Warnung: Beschreibung", "instruction": "Warnung: Handlungsempfehlung",
	"sender": "Warnung: Absender", "start": "Warnung: Beginn", "end": "Warnung: Ende", "event": "Neue Warnung",
	"none": "Keine", "minor": "Gering", "moderate": "Mäßig", "severe": "Schwer", "extreme": "Extrem",
	"device": "NINA",
}

var textEN = map[string]string{
	"active": "Warning active", "count": "Active warnings", "highest": "Highest severity",
	"headline": "Warning: headline", "description": "Warning: description", "instruction": "Warning: instruction",
	"sender": "Warning: sender", "start": "Warning: start", "end": "Warning: end", "event": "New warning",
	"none": "None", "minor": "Minor", "moderate": "Moderate", "severe": "Severe", "extreme": "Extreme",
	"device": "NINA",
}

// text returns the name with the given key in the locale (normalized here).
func text(locale, key string) string {
	if normalizeLocale(locale) == "en" {
		return textEN[key]
	}
	return textDE[key]
}

// regionName is the name of the device of a region. The plugin does not
// resolve the key to a place name (that needs the 1 MB Regionalschlüssel
// list), so it is "NINA <ARS>"; the administrator renames the device.
func regionName(ars string) string { return "NINA " + ars }
