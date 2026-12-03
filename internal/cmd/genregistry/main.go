// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

// Command genregistry builds the embedded CRS registry from a local PROJ
// installation.
//
// It reads the PROJ database (proj.db) through the sqlite3 command line
// tool and asks projinfo for the PROJ string of every geographic and
// projected CRS of the EPSG and ESRI authorities, and for the coordinate
// operations from each CRS to WGS 84 (EPSG:4326). The result is a gzip
// compressed, tab separated file read by the internal/registry package.
//
// No sqlite library is linked: the tools sqlite3 and projinfo must be on
// the PATH (or given with -sqlite3 and -projinfo) when this runs, but not
// when the library is used.
//
// Usage:
//
//	go run ./internal/cmd/genregistry -o internal/registry/registry.tsv.gz
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

func main() {
	var (
		out      = flag.String("o", "registry.tsv.gz", "output file")
		db       = flag.String("db", "", "path to proj.db (default: from projinfo --searchpaths)")
		sqlite   = flag.String("sqlite3", "sqlite3", "sqlite3 command")
		projinfo = flag.String("projinfo", "projinfo", "projinfo command")
		workers  = flag.Int("j", runtime.NumCPU(), "parallel projinfo calls")
		limit    = flag.Int("limit", 0, "only process this many CRSs (debugging)")
	)
	flag.Parse()

	g := &generator{sqlite: *sqlite, projinfo: *projinfo}
	if *db == "" {
		p, err := g.findDB()
		if err != nil {
			log.Fatal(err)
		}
		*db = p
	}
	g.db = *db

	meta, err := g.metadata()
	if err != nil {
		log.Fatal(err)
	}
	crss, err := g.listCRS()
	if err != nil {
		log.Fatal(err)
	}
	if *limit > 0 && *limit < len(crss) {
		crss = crss[:*limit]
	}
	log.Printf("%d CRSs from %s", len(crss), g.db)

	g.resolveAll(crss, *workers)

	if err := write(*out, meta, crss); err != nil {
		log.Fatal(err)
	}
	n := 0
	for _, c := range crss {
		if c.proj != "" {
			n++
		}
	}
	log.Printf("wrote %s: %d entries, %d with a PROJ string", *out, len(crss), n)
}

type generator struct {
	db, sqlite, projinfo string
}

// crs is one row of the registry.
type crs struct {
	auth, code string
	kind       string // "G" geographic 2D, "G3" geographic 3D, "P" projected
	deprecated bool
	name       string
	datum      string // datum name, used to recognise the WGS 84 and NAD83 families
	alias      string // Esri name of an EPSG CRS
	datumAlias string // Esri name of the datum
	unitDeg    float64
	west       float64
	south      float64
	east       float64
	north      float64
	hasArea    bool

	proj      string // PROJ string, with datum terms rewritten (see resolve)
	err       string // projinfo error, when there is no PROJ string
	flags     string // see the registry package documentation
	transform string // operation the +towgs84 terms came from
}

func (g *generator) findDB() (string, error) {
	b, err := exec.Command(g.projinfo, "--searchpaths").Output()
	if err != nil {
		return "", fmt.Errorf("projinfo --searchpaths: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		p := strings.TrimSpace(line) + "/proj.db"
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("proj.db not found; use -db")
}

func (g *generator) query(sql string) ([][]string, error) {
	cmd := exec.Command(g.sqlite, "-readonly", "-batch", "-noheader", "-tabs", g.db, sql)
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("sqlite3: %v", err)
	}
	var rows [][]string
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if line == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	return rows, nil
}

func (g *generator) metadata() ([]string, error) {
	rows, err := g.query(`select key, value from metadata where key in
		('PROJ.VERSION','EPSG.VERSION','EPSG.DATE','ESRI.VERSION','ESRI.DATE') order by key`)
	if err != nil {
		return nil, err
	}
	var meta []string
	for _, r := range rows {
		meta = append(meta, r[0]+"="+r[1])
	}
	return meta, nil
}

const crsSQL = `
select 'G' || case g.type when 'geographic 3D' then '3' else '' end,
       g.auth_name, g.code, g.deprecated, g.name, coalesce(d.name, ''),
       coalesce((select u.conv_factor from axis a join unit_of_measure u
                  on u.auth_name = a.uom_auth_name and u.code = a.uom_code
                 where a.coordinate_system_auth_name = g.coordinate_system_auth_name
                   and a.coordinate_system_code = g.coordinate_system_code
                   and a.coordinate_system_order = 1), 0),
       coalesce((select x.alt_name from alias_name x where x.table_name = 'geodetic_crs'
                   and x.auth_name = g.auth_name and x.code = g.code and x.source = 'ESRI'
                 order by x.alt_name limit 1), ''),
       coalesce((select x.alt_name from alias_name x where x.table_name = 'geodetic_datum'
                   and x.auth_name = d.auth_name and x.code = d.code and x.source = 'ESRI'
                 order by x.alt_name limit 1), '')
  from geodetic_crs g
  left join geodetic_datum d on d.auth_name = g.datum_auth_name and d.code = g.datum_code
 where g.auth_name in ('EPSG', 'ESRI') and g.type in ('geographic 2D', 'geographic 3D')
union all
select 'P', p.auth_name, p.code, p.deprecated, p.name,
       coalesce(d.name, case when p.text_definition is not null then p.text_definition else '' end),
       0,
       coalesce((select x.alt_name from alias_name x where x.table_name = 'projected_crs'
                   and x.auth_name = p.auth_name and x.code = p.code and x.source = 'ESRI'
                 order by x.alt_name limit 1), ''),
       coalesce((select x.alt_name from alias_name x where x.table_name = 'geodetic_datum'
                   and x.auth_name = d.auth_name and x.code = d.code and x.source = 'ESRI'
                 order by x.alt_name limit 1), '')
  from projected_crs p
  left join geodetic_crs g on g.auth_name = p.geodetic_crs_auth_name and g.code = p.geodetic_crs_code
  left join geodetic_datum d on d.auth_name = g.datum_auth_name and d.code = g.datum_code
 where p.auth_name in ('EPSG', 'ESRI')
`

const areaSQL = `
select u.object_auth_name, u.object_code, e.west_lon, e.south_lat, e.east_lon, e.north_lat
  from usage u join extent e on e.auth_name = u.extent_auth_name and e.code = u.extent_code
 where u.object_table_name in ('geodetic_crs', 'projected_crs')
   and u.object_auth_name in ('EPSG', 'ESRI')
`

func (g *generator) listCRS() ([]*crs, error) {
	rows, err := g.query(crsSQL)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*crs{}
	var list []*crs
	for _, r := range rows {
		if len(r) < 9 {
			return nil, fmt.Errorf("bad row %q", r)
		}
		c := &crs{kind: r[0], auth: r[1], code: r[2], deprecated: r[3] == "1", name: r[4], datum: r[5], unitDeg: 1,
			alias: r[7], datumAlias: r[8]}
		if c.kind != "P" {
			if f, err := strconv.ParseFloat(r[6], 64); err == nil && f > 0 {
				c.unitDeg = math.Round(f/(math.Pi/180)*1e12) / 1e12
			}
		}
		if c.kind == "P" && strings.Contains(c.datum, "DATUM[") {
			// ESRI CRS defined by WKT: keep only the datum name.
			if m := datumRe.FindStringSubmatch(c.datum); m != nil {
				c.datum = m[1]
			} else {
				c.datum = ""
			}
		}
		key := c.auth + ":" + c.code
		if _, dup := byKey[key]; dup {
			continue
		}
		byKey[key] = c
		list = append(list, c)
	}

	areas, err := g.query(areaSQL)
	if err != nil {
		return nil, err
	}
	best := map[string]float64{}
	for _, r := range areas {
		c := byKey[r[0]+":"+r[1]]
		if c == nil {
			continue
		}
		w, _ := strconv.ParseFloat(r[2], 64)
		s, _ := strconv.ParseFloat(r[3], 64)
		e, _ := strconv.ParseFloat(r[4], 64)
		n, _ := strconv.ParseFloat(r[5], 64)
		width := e - w
		if width < 0 {
			width += 360
		}
		a := width * (n - s)
		if prev, ok := best[r[0]+":"+r[1]]; ok && prev >= a {
			continue
		}
		best[r[0]+":"+r[1]] = a
		c.west, c.south, c.east, c.north, c.hasArea = w, s, e, n, true
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].auth != list[j].auth {
			return list[i].auth < list[j].auth
		}
		a, errA := strconv.Atoi(list[i].code)
		b, errB := strconv.Atoi(list[j].code)
		if errA == nil && errB == nil {
			return a < b
		}
		return list[i].code < list[j].code
	})
	return list, nil
}

var datumRe = regexp.MustCompile(`DATUM\["([^"]+)"`)

func (g *generator) resolveAll(list []*crs, workers int) {
	var wg sync.WaitGroup
	ch := make(chan *crs)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range ch {
				g.resolve(c)
			}
		}()
	}
	for i, c := range list {
		if i%500 == 0 {
			log.Printf("%d/%d", i, len(list))
		}
		ch <- c
	}
	close(ch)
	wg.Wait()
}

func (g *generator) resolve(c *crs) {
	id := c.auth + ":" + c.code
	out, err := exec.Command(g.projinfo, "-q", "-o", "PROJ", "--single-line", id).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(s, "+proj=") {
		c.err = strings.ReplaceAll(firstLine(s), "\t", " ")
		if c.err == "" && err != nil {
			c.err = err.Error()
		}
		return
	}
	base, gridNull := stripDatum(s)

	var towgs84 string
	switch {
	case gridNull:
		// +nadgrids=@null: geographic coordinates are taken as WGS 84 as
		// they are (Web Mercator and its relatives).
		c.transform = "null grid"
	case isWGS84Family(c.datum) || isNAD83Family(c.datum):
		// The WGS 84 and NAD83 families are treated as coincident with
		// WGS 84, as PROJ does when no grids are used.
		towgs84 = "0,0,0"
		c.transform = "coincident"
	default:
		ops, err := g.operations(id)
		if err != nil {
			c.flags += "b"
			break
		}
		towgs84, c.transform, c.flags = choose(ops)
	}
	if towgs84 != "" {
		base = insertBefore(base, "+towgs84="+towgs84)
	}
	c.proj = base
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// datums that PROJ strings may name, and what they stand for apart from
// any datum shift.
var datumEllps = map[string]string{
	"WGS84":         "+ellps=WGS84",
	"NAD83":         "+ellps=GRS80",
	"NAD27":         "+ellps=clrk66",
	"GGRS87":        "+ellps=GRS80",
	"potsdam":       "+ellps=bessel",
	"carthage":      "+ellps=clrk80ign",
	"hermannskogel": "+ellps=bessel",
	"ire65":         "+ellps=mod_airy",
	"nzgd49":        "+ellps=intl",
	"OSGB36":        "+ellps=airy",
}

// stripDatum removes the datum shift terms (+datum, +towgs84, +nadgrids)
// from a PROJ string, keeping the ellipsoid. It reports whether the
// string used the identity grid (+nadgrids=@null), which is kept.
func stripDatum(s string) (string, bool) {
	var out []string
	gridNull := false
	for _, w := range strings.Fields(s) {
		switch {
		case strings.HasPrefix(w, "+datum="):
			e, ok := datumEllps[strings.TrimPrefix(w, "+datum=")]
			if !ok {
				log.Fatalf("unknown datum in %q", s)
			}
			out = append(out, e)
		case strings.HasPrefix(w, "+towgs84="):
		case w == "+nadgrids=@null":
			gridNull = true
			out = append(out, w)
		case strings.HasPrefix(w, "+nadgrids="):
		default:
			out = append(out, w)
		}
	}
	return strings.Join(out, " "), gridNull
}

// insertBefore puts term before the trailing +units/+to_meter/+no_defs
// terms, where PROJ puts +towgs84.
func insertBefore(s, term string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if strings.HasPrefix(w, "+units=") || strings.HasPrefix(w, "+to_meter=") ||
			w == "+no_defs" || w == "+type=crs" || w == "+wktext" {
			return strings.Join(append(words[:i:i], append([]string{term}, words[i:]...)...), " ")
		}
	}
	return s + " " + term
}

var nad83Re = regexp.MustCompile(`(?i)North[ _]American[ _](Datum[ _])?1983|NAD[ _]?1983|NAD83`)
var wgs84Re = regexp.MustCompile(`(?i)^(D_)?(World Geodetic System 1984|WGS[ _]?1984|WGS 84)`)

func isNAD83Family(datum string) bool { return nad83Re.MatchString(datum) }
func isWGS84Family(datum string) bool { return wgs84Re.MatchString(datum) }

// operation is one candidate from projinfo, in PROJ's order of preference.
type operation struct {
	id, name string
	pipeline string
}

func (g *generator) operations(id string) ([]operation, error) {
	out, err := exec.Command(g.projinfo, "-s", id, "-t", "EPSG:4326", "-o", "PROJ",
		"--spatial-test", "intersects", "--grid-check", "none", "--single-line").Output()
	if err != nil {
		return nil, err
	}
	var ops []operation
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var cur *operation
	state := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "Operation No."):
			ops = append(ops, operation{})
			cur = &ops[len(ops)-1]
			state = 1
		case cur == nil || line == "" || strings.HasPrefix(line, "---"):
		case state == 1:
			parts := strings.SplitN(line, ", ", 3)
			cur.id = parts[0]
			if len(parts) > 1 {
				cur.name = parts[1]
			}
			state = 2
		case line == "PROJ string:":
			state = 3
		case state == 3:
			cur.pipeline = line
			state = 4
		}
	}
	return ops, sc.Err()
}

// opKind classifies a candidate operation.
type opKind int

const (
	kindOther    opKind = iota // not representable as +towgs84
	kindBallpark               // no known transformation
	kindGrid                   // needs a grid
	kindHelmert                // a single 3 or 7 parameter Helmert
	kindNull                   // no shift at all
)

func classify(op operation) (opKind, string) {
	if strings.Contains(op.name, "Ballpark") {
		return kindBallpark, ""
	}
	if strings.Contains(op.pipeline, "+grids=") || strings.Contains(op.pipeline, "gridshift") ||
		strings.Contains(op.pipeline, "+proj=deformation") {
		return kindGrid, ""
	}
	steps := strings.Split(op.pipeline, " +step ")
	var towgs84 string
	helmerts := 0
	seenCart := false
	for _, st := range steps {
		words := strings.Fields(st)
		var name string
		params := map[string]string{}
		inv := false
		for _, w := range words {
			w = strings.TrimPrefix(w, "+")
			k, v, _ := strings.Cut(w, "=")
			if k == "proj" {
				name = v
			} else if k == "inv" {
				inv = true
			} else {
				params[k] = v
			}
		}
		switch name {
		case "cart":
			seenCart = true
			continue
		case "pipeline", "axisswap", "unitconvert", "push", "pop", "noop", "longlat", "latlong":
			continue
		case "helmert":
			helmerts++
			t, ok := helmertToWGS84(params, inv)
			if !ok {
				return kindOther, ""
			}
			towgs84 = t
		default:
			// The inverse projection that opens a pipeline from a
			// projected CRS, or the forward one that closes it.
			if inv && !seenCart {
				continue
			}
			return kindOther, ""
		}
	}
	switch helmerts {
	case 0:
		return kindNull, "0,0,0"
	case 1:
		return kindHelmert, towgs84
	}
	return kindOther, ""
}

// helmertToWGS84 converts the parameters of a PROJ helmert step into
// +towgs84 terms (position vector convention).
func helmertToWGS84(p map[string]string, inv bool) (string, bool) {
	if inv {
		return "", false
	}
	for k := range p {
		switch k {
		case "x", "y", "z", "rx", "ry", "rz", "s", "convention":
		default:
			return "", false
		}
	}
	get := func(k string) float64 {
		f, _ := strconv.ParseFloat(p[k], 64)
		return f
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	x, y, z := get("x"), get("y"), get("z")
	_, rot := p["rx"]
	_, scale := p["s"]
	if !rot && !scale {
		return f(x) + "," + f(y) + "," + f(z), true
	}
	rx, ry, rz, s := get("rx"), get("ry"), get("rz"), get("s")
	switch p["convention"] {
	case "position_vector":
	case "coordinate_frame":
		rx, ry, rz = -rx, -ry, -rz
	default:
		return "", false
	}
	return strings.Join([]string{f(x), f(y), f(z), f(rx), f(ry), f(rz), f(s)}, ","), true
}

// choose picks the +towgs84 terms and flags from the candidate operations.
func choose(ops []operation) (towgs84, transform, flags string) {
	if len(ops) == 0 {
		return "", "", "b"
	}
	kind0, t0 := classify(ops[0])
	switch kind0 {
	case kindHelmert, kindNull:
		return t0, opName(ops[0]), ""
	case kindBallpark:
		return "", "", "b"
	case kindGrid:
		flags = "g"
	default:
		flags = "x"
	}
	for _, op := range ops[1:] {
		k, t := classify(op)
		if k == kindHelmert || k == kindNull {
			return t, opName(op), flags
		}
	}
	return "", opName(ops[0]), flags
}

func opName(op operation) string {
	if op.id != "" && op.id != "unknown id" && !strings.HasPrefix(op.id, "DERIVED_FROM") {
		return op.id
	}
	n := op.name
	if i := strings.LastIndex(n, " + "); i >= 0 {
		n = n[i+3:]
	}
	return n
}

func write(path string, meta []string, list []*crs) error {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(zw)
	fmt.Fprintln(w, "# CRS registry generated by internal/cmd/genregistry from the PROJ database. Do not edit.")
	fmt.Fprintln(w, "# Contains data from the EPSG Geodetic Parameter Dataset (see EPSG-TERMS.md) and from Esri.")
	for _, m := range meta {
		fmt.Fprintln(w, "# "+m)
	}
	fmt.Fprintln(w, "# auth\tcode\tkind\tdeprecated\tunit_deg\twest\tsouth\teast\tnorth\tflags\ttransform\tname\talias\tdatum\tdatum_alias\tproj")
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	for _, c := range list {
		dep := "0"
		if c.deprecated {
			dep = "1"
		}
		var area [4]string
		if c.hasArea {
			area = [4]string{num(c.west), num(c.south), num(c.east), num(c.north)}
		}
		proj := c.proj
		if proj == "" {
			proj = "!" + c.err
		}
		fields := []string{c.auth, c.code, c.kind, dep, num(c.unitDeg),
			area[0], area[1], area[2], area[3], c.flags, c.transform, clean(c.name),
			clean(c.alias), clean(c.datum), clean(c.datumAlias), proj}
		fmt.Fprintln(w, strings.Join(fields, "\t"))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func clean(s string) string {
	return strings.NewReplacer("\t", " ", "\n", " ").Replace(s)
}
