package main

//go:generate go run ./tools/genregions

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// The embedded tables come from the official Regionalschlüssel of the
// Statistisches Bundesamt (see README); `go generate` rebuilds them.
//
//go:embed data/regions.json
var regionsJSON []byte

//go:embed data/gemeinden.json
var gemeindenJSON []byte

// regionInfo is one Kreis or kreisfreie Stadt.
type regionInfo struct {
	ARS      string `json:"ars"` // Kreis level, twelve digits with seven trailing zeros
	Name     string `json:"name"`
	Official string `json:"official"`
	State    string `json:"state"`

	foldName, foldOfficial string
	gemeinden              []foldedName
}

type foldedName struct{ name, fold string }

type regionTable struct {
	list  []*regionInfo // sorted by ARS
	byARS map[string]*regionInfo
}

var (
	tableOnce sync.Once
	table     *regionTable
)

// regions returns the table (parsed once). The data is part of the binary,
// so a parse error is a build defect.
func regions() *regionTable {
	tableOnce.Do(func() {
		var rf struct {
			Kreise []*regionInfo `json:"kreise"`
		}
		var gf struct {
			Gemeinden map[string][]string `json:"gemeinden"`
		}
		if err := json.Unmarshal(regionsJSON, &rf); err != nil {
			panic("regions.json: " + err.Error())
		}
		if err := json.Unmarshal(gemeindenJSON, &gf); err != nil {
			panic("gemeinden.json: " + err.Error())
		}
		t := &regionTable{list: rf.Kreise, byARS: map[string]*regionInfo{}}
		for _, r := range t.list {
			r.foldName, r.foldOfficial = fold(r.Name), fold(r.Official)
			for _, g := range gf.Gemeinden[r.ARS[:5]] {
				r.gemeinden = append(r.gemeinden, foldedName{g, fold(g)})
			}
			t.byARS[r.ARS] = r
		}
		table = t
	})
	return table
}

// lookupRegion returns the Kreis of a normalised ARS.
func lookupRegion(ars string) (*regionInfo, bool) {
	r, ok := regions().byARS[ars]
	return r, ok
}

// displayName is the name of a region: from the table, else the ARS.
func displayName(ars string) string {
	if r, ok := lookupRegion(ars); ok {
		return r.Name
	}
	return ars
}

var foldReplacer = strings.NewReplacer(
	"ä", "a", "ö", "o", "ü", "u", "ß", "ss", "é", "e", "è", "e", "ê", "e", "á", "a", "à", "a", "â", "a",
	"ô", "o", "ó", "o", "î", "i", "í", "i", "ç", "c", "ñ", "n", "ú", "u", "û", "u",
	"ae", "a", "oe", "o", "ue", "u", // so that "Roesrath" finds "Rösrath" and the other way round
	"-", " ", ".", " ", ",", " ", "(", " ", ")", " ", "/", " ",
)

// fold makes names comparable: lower case, no umlauts or accents (ä and ae
// both become a), punctuation as blank, blanks collapsed.
func fold(s string) string {
	return strings.Join(strings.Fields(foldReplacer.Replace(strings.ToLower(s))), " ")
}

// searchHit is one result of search.
type searchHit struct {
	ARS   string `json:"ars"`
	Name  string `json:"name"`
	State string `json:"state"`
	// Via is the municipality that matched, empty if the Kreis name did.
	Via   string `json:"via,omitempty"`
	Added bool   `json:"added"`
	tier  int
}

const (
	maxHits  = 20
	minQuery = 2 // runes
)

// search finds Kreise by name or by the name of one of their municipalities
// (case, umlauts and punctuation do not matter). Prefix matches come first,
// Kreis names before municipality names, then substring matches; each tier
// is sorted by name. At most maxHits results, each Kreis once. added says
// which ARS already exist.
func search(q string, added func(ars string) bool) []searchHit {
	fq := fold(q)
	if len([]rune(fq)) < minQuery {
		return []searchHit{}
	}
	var hits []searchHit
	for _, r := range regions().list {
		best := searchHit{tier: 99}
		consider := func(tier int, via string) {
			if tier < best.tier {
				best = searchHit{ARS: r.ARS, Name: r.Name, State: r.State, Via: via, tier: tier}
			}
		}
		switch {
		case strings.HasPrefix(r.foldName, fq) || strings.HasPrefix(r.foldOfficial, fq):
			consider(0, "")
		case strings.Contains(r.foldName, fq) || strings.Contains(r.foldOfficial, fq):
			consider(2, "")
		}
		if best.tier > 1 {
			for _, g := range r.gemeinden {
				if g.fold == fq || strings.HasPrefix(g.fold, fq) {
					consider(1, g.name)
					break
				}
			}
		}
		if best.tier > 2 {
			for _, g := range r.gemeinden {
				if strings.Contains(g.fold, fq) {
					consider(3, g.name)
					break
				}
			}
		}
		if best.tier < 99 {
			hits = append(hits, best)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if fa, fb := fold(a.Name), fold(b.Name); fa != fb {
			return fa < fb
		}
		return a.ARS < b.ARS
	})
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}
	for i := range hits {
		hits[i].Added = added != nil && added(hits[i].ARS)
	}
	return hits
}
