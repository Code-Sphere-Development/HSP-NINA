package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// config is the plugin configuration (plugin/schema.json), with defaults
// applied.
type config struct {
	Regions        []string // normalised ARS, in configured order, unique
	PollMinutes    int
	MinSeverity    string // minor, moderate, severe or extreme
	IncludeDWD     bool
	IgnoreAllClear bool
}

const (
	defaultPollMinutes = 5
	minPollMinutes     = 1
	maxPollMinutes     = 60
	maxRegions         = 10
	// minPollGap is the shortest time between two requests for one region,
	// whatever the configuration or a refresh action says.
	minPollGap = 60 * time.Second
)

var digits = regexp.MustCompile(`^[0-9]+$`)

// normalizeARS turns an Amtlicher Regionalschlüssel into the form NINA
// expects. NINA serves district (Kreis) level only: the first five digits
// identify the district, the last seven are replaced by zeros. Both the
// twelve-digit key and the five-digit district key are accepted.
func normalizeARS(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !digits.MatchString(s) || (len(s) != 5 && len(s) != 12) {
		return "", fmt.Errorf("region %q: must be a 12-digit ARS (or the 5-digit district)", s)
	}
	return s[:5] + "0000000", nil
}

// parseRegions reads the regions: a JSON array of strings, or one string
// separated by commas, semicolons or white space. Duplicates (also after
// normalisation) are dropped.
func parseRegions(raw json.RawMessage) ([]string, error) {
	var list []string
	var one string
	switch {
	case len(raw) == 0 || string(raw) == "null":
	case json.Unmarshal(raw, &list) == nil:
	case json.Unmarshal(raw, &one) == nil:
		list = strings.FieldsFunc(one, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '\r' })
	default:
		return nil, errors.New("configuration: regions must be a list of strings")
	}
	var out []string
	for _, item := range list {
		if strings.TrimSpace(item) == "" {
			continue
		}
		n, err := normalizeARS(item)
		if err != nil {
			return nil, fmt.Errorf("configuration: %w", err)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("configuration: regions is required (1 to 10 regional keys)")
	}
	if len(out) > maxRegions {
		return nil, fmt.Errorf("configuration: at most %d regions", maxRegions)
	}
	return out, nil
}

// parseConfig validates the configuration.
func parseConfig(raw json.RawMessage) (config, error) {
	var in struct {
		Regions        json.RawMessage `json:"regions"`
		PollMinutes    *int            `json:"poll_minutes"`
		MinSeverity    *string         `json:"min_severity"`
		IncludeDWD     *bool           `json:"include_dwd"`
		IgnoreAllClear *bool           `json:"ignore_all_clear"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return config{}, errors.New("configuration is not a JSON object of the expected shape")
		}
	}
	c := config{PollMinutes: defaultPollMinutes, MinSeverity: "minor", IncludeDWD: true, IgnoreAllClear: true}
	var err error
	if c.Regions, err = parseRegions(in.Regions); err != nil {
		return config{}, err
	}
	if p := in.PollMinutes; p != nil {
		if *p < minPollMinutes || *p > maxPollMinutes {
			return config{}, errors.New("configuration: poll_minutes must be between 1 and 60")
		}
		c.PollMinutes = *p
	}
	if s := in.MinSeverity; s != nil {
		l := strings.ToLower(strings.TrimSpace(*s))
		if severityRank(l) == 0 {
			return config{}, errors.New("configuration: min_severity must be minor, moderate, severe or extreme")
		}
		c.MinSeverity = l
	}
	if in.IncludeDWD != nil {
		c.IncludeDWD = *in.IncludeDWD
	}
	if in.IgnoreAllClear != nil {
		c.IgnoreAllClear = *in.IgnoreAllClear
	}
	return c, nil
}

func (c config) pollEvery() time.Duration { return time.Duration(c.PollMinutes) * time.Minute }

// sameFilters: the settings that decide which warnings count.
func (c config) sameFilters(o config) bool {
	return c.MinSeverity == o.MinSeverity && c.IncludeDWD == o.IncludeDWD && c.IgnoreAllClear == o.IgnoreAllClear
}

func (c config) equal(o config) bool {
	return c.sameFilters(o) && c.PollMinutes == o.PollMinutes && slices.Equal(c.Regions, o.Regions)
}
