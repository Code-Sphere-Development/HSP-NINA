package main

import (
	"html"
	"regexp"
	"sort"
	"strings"
	"time"
)

// warning is one active warning of a region.
type warning struct {
	ID          string
	Hash        string
	Headline    string
	Description string // plain text
	Instruction string // plain text
	Sender      string
	Provider    string
	Severity    string // minor, moderate, severe or extreme
	MsgType     string
	Sent        time.Time
	Start       time.Time
	Expires     time.Time
}

// severityRank orders the CAP severities; 0 means unknown word.
func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minor":
		return 1
	case "moderate":
		return 2
	case "severe":
		return 3
	case "extreme":
		return 4
	}
	return 0
}

var severityNames = [...]string{"", "minor", "moderate", "severe", "extreme"}

// normSeverity maps the API's Minor/Moderate/Severe/Extreme (and anything
// else, e.g. "Unknown" or an empty value) to minor…extreme; unknown values
// count as minor so that a warning is never lost for a missing field.
func normSeverity(s string) string {
	if r := severityRank(s); r > 0 {
		return severityNames[r]
	}
	return "minor"
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

// allClear: an "Entwarnung" (msgType Cancel, or a headline that says so).
func allClear(msgType, headline string) bool {
	return strings.EqualFold(strings.TrimSpace(msgType), "cancel") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(headline)), "entwarnung")
}

// wanted applies the configured filters to a dashboard item, before any
// detail is fetched.
func (c config) wanted(it dashItem) bool {
	d := it.Payload.Data
	if !c.IncludeDWD && strings.EqualFold(strings.TrimSpace(d.Provider), "dwd") {
		return false
	}
	if c.IgnoreAllClear && allClear(d.MsgType, headline(it)) {
		return false
	}
	return severityRank(normSeverity(d.Severity)) >= severityRank(c.MinSeverity)
}

func headline(it dashItem) string {
	if h := strings.TrimSpace(it.Payload.Data.Headline); h != "" {
		return h
	}
	if t, ok := it.I18nTitle["de"].(string); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// fromDash is a warning from the dashboard entry alone (used until, or
// without, the details).
func fromDash(it dashItem) warning {
	d := it.Payload.Data
	return warning{ID: it.ID, Hash: it.Payload.Hash, Headline: headline(it), Provider: strings.ToUpper(strings.TrimSpace(d.Provider)),
		Severity: normSeverity(d.Severity), MsgType: d.MsgType,
		Sent: parseTime(it.Sent), Start: parseTime(it.Start), Expires: parseTime(it.Expires)}
}

// withDetail merges the details into the dashboard's warning. The dashboard
// wins for severity, provider and hash (the filters decided on them); the
// detail fills texts, sender and times.
func (w warning) withDetail(d detail) warning {
	if len(d.Info) == 0 {
		return w
	}
	in := d.Info[0]
	if h := strings.TrimSpace(in.Headline); h != "" {
		w.Headline = h
	}
	w.Description = cleanText(in.Description)
	instr := in.Instruction
	for _, p := range in.Parameter {
		if instr == "" && p.ValueName == "instructionText" {
			instr = p.Value
		}
	}
	w.Instruction = cleanText(instr)
	w.Sender = strings.TrimSpace(in.SenderName)
	if w.Sender == "" {
		w.Sender = strings.TrimSpace(d.Sender)
	}
	if w.Sent.IsZero() {
		w.Sent = parseTime(d.Sent)
	}
	if w.Start.IsZero() {
		if w.Start = parseTime(in.Onset); w.Start.IsZero() {
			w.Start = parseTime(in.Effective)
		}
	}
	if w.Expires.IsZero() {
		w.Expires = parseTime(in.Expires)
	}
	return w
}

var (
	reBreak = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li)\s*/?\s*>`)
	reTag   = regexp.MustCompile(`<[^>]*>`)
	reBlank = regexp.MustCompile(`[ \t]+`)
	reLines = regexp.MustCompile(`\n{3,}`)
)

// cleanText turns the API's HTML-ish text into plain text: line breaks are
// kept, tags dropped, entities decoded.
func cleanText(s string) string {
	s = reBreak.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r", "")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reBlank.ReplaceAllString(l, " "))
	}
	return strings.TrimSpace(reLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// maxStateText is the length of a text in a sensor value; the full text is
// reported along with it.
const maxStateText = 255

// truncate cuts s to n runes, adding an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// sortWarnings orders by severity (highest first), then newest first, then
// ID, so the order is always the same.
func sortWarnings(ws []warning) {
	sort.SliceStable(ws, func(i, j int) bool {
		a, b := ws[i], ws[j]
		if ra, rb := severityRank(a.Severity), severityRank(b.Severity); ra != rb {
			return ra > rb
		}
		if !a.Sent.Equal(b.Sent) {
			return a.Sent.After(b.Sent)
		}
		return a.ID < b.ID
	})
}

// sortBySent orders oldest first (ID breaks ties), the order events fire in.
func sortBySent(ws []warning) {
	sort.SliceStable(ws, func(i, j int) bool {
		if !ws[i].Sent.Equal(ws[j].Sent) {
			return ws[i].Sent.Before(ws[j].Sent)
		}
		return ws[i].ID < ws[j].ID
	})
}
