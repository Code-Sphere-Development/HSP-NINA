// Command genregions builds data/regions.json (all Kreise and kreisfreie
// Städte, with their Kreis-level ARS) and data/gemeinden.json (the municipality
// names of each Kreis) from the official Regionalschlüssel code lists of the
// Statistisches Bundesamt, published in the XRepository. Run it with
// `go generate ./...` from the repository root; the output is committed, the
// plugin never downloads anything.
//
// Sources (both public, as pointed to by the NINA API documentation):
//
//	Regionalschlüssel (all Gemeinden, incl. the kreisfreie Städte)
//	Kreis             (all Kreise and kreisfreie Städte)
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultRS    = "https://www.xrepository.de/api/xrepository/urn:de:bund:destatis:bevoelkerungsstatistik:schluessel:rs_2026-11-30/download/Regionalschl_ssel_2026-11-30.json"
	defaultKreis = "https://www.xrepository.de/api/xrepository/urn:de:bund:destatis:bevoelkerungsstatistik:schluessel:kreis_2026-01-31/download/Kreis_2026-01-31.json"
)

var states = map[string]string{
	"01": "Schleswig-Holstein", "02": "Hamburg", "03": "Niedersachsen", "04": "Bremen", "05": "Nordrhein-Westfalen",
	"06": "Hessen", "07": "Rheinland-Pfalz", "08": "Baden-Württemberg", "09": "Bayern", "10": "Saarland", "11": "Berlin",
	"12": "Brandenburg", "13": "Mecklenburg-Vorpommern", "14": "Sachsen", "15": "Sachsen-Anhalt", "16": "Thüringen",
}

type codeList struct {
	Meta struct {
		Version string `json:"version"`
	} `json:"metadaten"`
	Data [][]*string `json:"daten"`
}

type kreis struct {
	ARS      string `json:"ars"`
	Name     string `json:"name"`
	Official string `json:"official"`
	State    string `json:"state"`
}

type regionsFile struct {
	Source  string  `json:"source"`
	Version string  `json:"version"`
	Kreise  []kreis `json:"kreise"`
}

type gemeindenFile struct {
	Source   string              `json:"source"`
	Version  string              `json:"version"`
	Gemeinde map[string][]string `json:"gemeinden"`
}

func fetch(src string) (codeList, error) {
	var r io.ReadCloser
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		c := &http.Client{Timeout: 60 * time.Second}
		resp, err := c.Get(src)
		if err != nil {
			return codeList{}, err
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return codeList{}, fmt.Errorf("%s: HTTP %d", src, resp.StatusCode)
		}
		r = resp.Body
	} else {
		f, err := os.Open(src)
		if err != nil {
			return codeList{}, err
		}
		r = f
	}
	defer r.Close()
	var l codeList
	if err := json.NewDecoder(io.LimitReader(r, 32<<20)).Decode(&l); err != nil {
		return codeList{}, fmt.Errorf("%s: %w", src, err)
	}
	return l, nil
}

func val(row []*string, i int) string {
	if i < len(row) && row[i] != nil {
		return *row[i]
	}
	return ""
}

// short drops the municipality or city type after the comma ("Köln, Stadt").
func short(name string) string {
	n, _, _ := strings.Cut(name, ", ")
	return strings.TrimSpace(n)
}

// landkreisName: a Landkreis without "Kreis"/"Region" in its name gets the
// word Landkreis in front, which also tells it from a city of the same name.
func landkreisName(name string) string {
	l := strings.ToLower(name)
	if strings.Contains(l, "kreis") || strings.HasPrefix(l, "region") || strings.HasPrefix(l, "städteregion") {
		return name
	}
	return "Landkreis " + name
}

func main() {
	rsSrc := flag.String("rs", defaultRS, "Regionalschlüssel code list (URL or file)")
	kreisSrc := flag.String("kreis", defaultKreis, "Kreis code list (URL or file)")
	out := flag.String("out", "data", "output directory")
	flag.Parse()
	if err := run(*rsSrc, *kreisSrc, *out); err != nil {
		fmt.Fprintln(os.Stderr, "genregions:", err)
		os.Exit(1)
	}
}

func run(rsSrc, kreisSrc, out string) error {
	rs, err := fetch(rsSrc)
	if err != nil {
		return err
	}
	kl, err := fetch(kreisSrc)
	if err != nil {
		return err
	}
	var kreise []kreis
	known := map[string]bool{}
	// Kreisfreie Städte: Gemeinde entries whose last seven digits are zero.
	for _, r := range rs.Data {
		ars, name := val(r, 0), val(r, 1)
		if len(ars) != 12 || !strings.HasSuffix(ars, "0000000") || val(r, 2) != "" {
			continue
		}
		kreise = append(kreise, kreis{ARS: ars, Name: short(name), Official: name, State: states[ars[:2]]})
		known[ars[:5]] = true
	}
	// Landkreise: the other Kreise of the Kreis list (no district notes).
	for _, r := range kl.Data {
		k, name := val(r, 0), val(r, 1)
		if len(k) != 5 || val(r, 2) != "" || known[k] {
			continue
		}
		kreise = append(kreise, kreis{ARS: k + "0000000", Name: landkreisName(name), Official: name, State: states[k[:2]]})
		known[k] = true
	}
	sort.Slice(kreise, func(i, j int) bool { return kreise[i].ARS < kreise[j].ARS })
	seen := map[string]string{}
	for _, k := range kreise {
		if o, dup := seen[k.Name]; dup {
			return fmt.Errorf("display name %q is not unique (%s, %s)", k.Name, o, k.ARS)
		}
		seen[k.Name] = k.ARS
	}
	gem := map[string][]string{}
	for _, r := range rs.Data {
		ars := val(r, 0)
		if len(ars) != 12 || val(r, 2) != "" || strings.HasSuffix(ars, "0000000") || !known[ars[:5]] {
			continue
		}
		n := short(val(r, 1))
		dup := false
		for _, e := range gem[ars[:5]] {
			dup = dup || e == n
		}
		if n != "" && !dup {
			gem[ars[:5]] = append(gem[ars[:5]], n)
		}
	}
	for _, l := range gem {
		sort.Strings(l)
	}
	src := "Statistisches Bundesamt, Regionalschlüssel (XRepository: schluessel:rs, schluessel:kreis)"
	if err := write(filepath.Join(out, "regions.json"), regionsFile{Source: src, Version: "rs " + rs.Meta.Version + ", kreis " + kl.Meta.Version, Kreise: kreise}); err != nil {
		return err
	}
	return write(filepath.Join(out, "gemeinden.json"), gemeindenFile{Source: src, Version: rs.Meta.Version, Gemeinde: gem})
}

func write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
