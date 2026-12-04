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
// operations PROJ would choose from when transforming without grids:
// from each CRS to WGS 84 (EPSG:4326), and between the geographic CRSs of
// every pair of datums the database links directly. It writes two gzip
// compressed, tab separated files read by the internal/registry package:
// registry.tsv.gz (the CRSs) and operations.tsv.gz (the operations).
//
// The operation lists must be the ones PROJ uses when no grid file is
// available, so PROJ must not see any grid: point PROJ_DATA at a
// directory that holds only proj.db (and proj.ini), and HOME at an empty
// directory so that the user's PROJ directory is not searched either.
// The command refuses to run when it finds grid files in PROJ's search
// path, unless -allow-grids is given. The network is always switched off
// (PROJ_NETWORK=OFF).
//
// With -grids DIR (the directory of the proj-data grid files, holding
// the same proj.db) it also asks projinfo, with PROJ_DATA set to DIR, for
// the lists PROJ uses when every grid is installed, and records them
// where they hold a grid-based operation: the grid_ops column of a CRS
// and the grid_list column of a datum pair. Grid operations are written
// as the explicit steps of PROJ's pipeline (see parseExplicit); those
// with steps the library cannot carry out (vertical grids, deformation
// models, tinshift, time-dependent Helmerts) are left out and flagged.
//
// No sqlite library is linked: the tools sqlite3 and projinfo must be on
// the PATH (or given with -sqlite3 and -projinfo) when this runs, but not
// when the library is used.
//
// Usage:
//
//	PROJ_DATA=/path/to/dir-with-only-proj.db HOME=/path/to/empty \
//	  go run ./internal/cmd/genregistry -grids /opt/homebrew/share/proj -o internal/registry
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
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
)

func main() {
	var (
		out        = flag.String("o", ".", "output directory")
		db         = flag.String("db", "", "path to proj.db (default: from projinfo --searchpaths)")
		sqlite     = flag.String("sqlite3", "sqlite3", "sqlite3 command")
		projinfo   = flag.String("projinfo", "projinfo", "projinfo command")
		workers    = flag.Int("j", runtime.NumCPU(), "parallel projinfo calls")
		limit      = flag.Int("limit", 0, "only process this many CRSs (debugging)")
		allowGrids = flag.Bool("allow-grids", false, "run even if PROJ can see grid files")
		gridDir    = flag.String("grids", "", "directory of PROJ's grid files (proj-data, with its proj.db): also record the operations PROJ uses with them")
	)
	flag.Parse()

	g := &generator{sqlite: *sqlite, projinfo: *projinfo, gridDir: *gridDir, methods: map[string]int{}}
	if !*allowGrids {
		if err := g.checkNoGrids(); err != nil {
			log.Fatal(err)
		}
	}
	if *db == "" {
		p, err := g.findDB()
		if err != nil {
			log.Fatal(err)
		}
		*db = p
	}
	g.db = *db
	if g.gridDir != "" {
		if err := sameFile(g.db, filepath.Join(g.gridDir, "proj.db")); err != nil {
			log.Fatal(err)
		}
	}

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

	tbl := newOpTable()
	for _, c := range crss {
		if c.ops != nil {
			c.list = strconv.Itoa(tbl.addList(c.ops, c.listFlags))
		}
		if c.gops != nil {
			c.glist = strconv.Itoa(tbl.addList(c.gops, c.gListFlags))
		}
	}
	pairs, err := g.datumPairs(crss)
	if err != nil {
		log.Fatal(err)
	}
	g.resolvePairs(pairs, *workers)
	for _, p := range pairs {
		if p.ops == nil && p.gops == nil {
			continue
		}
		f, gl := "", ""
		if p.ops != nil {
			f = strconv.Itoa(tbl.addList(p.ops, p.flags))
		}
		if p.gops != nil {
			gl = strconv.Itoa(tbl.addList(p.gops, p.gflags))
		}
		tbl.pairs = append(tbl.pairs, strings.Join([]string{"D", p.a, p.b, f, gl}, "\t"))
	}
	if len(g.methods) > 0 {
		log.Printf("operations left out of the grid lists, by method: %v", g.methods)
	}

	if err := write(filepath.Join(*out, "registry.tsv.gz"), meta, crss); err != nil {
		log.Fatal(err)
	}
	if err := writeOps(filepath.Join(*out, "operations.tsv.gz"), meta, tbl); err != nil {
		log.Fatal(err)
	}
	n := 0
	for _, c := range crss {
		if c.proj != "" {
			n++
		}
	}
	log.Printf("wrote %d CRSs (%d with a PROJ string), %d operations, %d lists, %d datum pairs",
		len(crss), n, len(tbl.ops), len(tbl.lists), len(tbl.pairs))
}

type generator struct {
	db, sqlite, projinfo string
	gridDir              string

	mu      sync.Mutex
	methods map[string]int // unsupported methods met in grid lists
}

// sameFile checks that the grid directory's proj.db is the database the
// registry is built from.
func sameFile(a, b string) error {
	x, err := os.ReadFile(a)
	if err != nil {
		return err
	}
	y, err := os.ReadFile(b)
	if err != nil {
		return fmt.Errorf("grid directory: %v", err)
	}
	if !bytes.Equal(x, y) {
		return fmt.Errorf("%s and %s differ: the grid directory must hold the same PROJ database", a, b)
	}
	return nil
}

// gridList returns PROJ's operations from src to dst with every grid of
// the grid directory installed, when that list holds an operation that
// reads a grid (else nil: the list is the grid-free one), and its flags.
func (g *generator) gridList(src, dst string) ([]*op, string) {
	if g.gridDir == "" {
		return nil, ""
	}
	ops, err := g.gridOperations(src, dst)
	if err != nil || len(ops) == 0 {
		return nil, ""
	}
	withGrid := false
	for _, o := range ops {
		if len(o.grids) > 0 || (o.method != "" && gridMethods[o.method]) {
			withGrid = true
		}
	}
	if !withGrid {
		return nil, ""
	}
	g.mu.Lock()
	for _, o := range ops {
		if !o.supported {
			g.methods[o.method]++
		}
	}
	g.mu.Unlock()
	keep, flags := candidates(ops)
	if keep == nil {
		keep = []*op{}
	}
	return keep, flags
}

// crs is one row of the registry.
type crs struct {
	auth, code string
	kind       string // "G" geographic 2D, "G3" geographic 3D, "P" projected
	deprecated bool
	name       string
	datum      string // datum name
	datumKey   string // datum "AUTH:CODE", when known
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
	transform string // first operation to WGS 84

	ops       []*op  // grid-free operations to WGS 84, nil when unknown
	listFlags string // flags of that list
	list      string // its index in the operations table, "=" for WGS 84 itself

	gops       []*op  // operations to WGS 84 with every grid installed, nil when the same
	gListFlags string // flags of that list
	glist      string // its index in the operations table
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
                 order by x.alt_name limit 1), ''),
       coalesce(d.auth_name || ':' || d.code, '')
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
                 order by x.alt_name limit 1), ''),
       coalesce(d.auth_name || ':' || d.code, '')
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
		if len(r) < 10 {
			return nil, fmt.Errorf("bad row %q", r)
		}
		c := &crs{kind: r[0], auth: r[1], code: r[2], deprecated: r[3] == "1", name: r[4], datum: r[5], unitDeg: 1,
			alias: r[7], datumAlias: r[8], datumKey: r[9]}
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

	// ESRI CRSs defined by WKT name their datum only: find its code.
	datums, err := g.query(`select name, auth_name || ':' || code from geodetic_datum where deprecated = 0
		union all select x.alt_name, x.auth_name || ':' || x.code from alias_name x
		 where x.table_name = 'geodetic_datum'`)
	if err != nil {
		return nil, err
	}
	datumKeys := map[string]string{}
	for _, r := range datums {
		if _, ok := datumKeys[r[0]]; !ok && len(r) == 2 {
			datumKeys[r[0]] = r[1]
		}
	}
	for _, c := range list {
		if c.datumKey == "" && c.datum != "" {
			c.datumKey = datumKeys[c.datum]
		}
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
	cmd := exec.Command(g.projinfo, "-q", "-o", "PROJ", "--single-line", id)
	cmd.Env = projinfoEnv()
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(s, "+proj=") {
		c.err = strings.ReplaceAll(firstLine(s), "\t", " ")
		if c.err == "" && err != nil {
			c.err = err.Error()
		}
		return
	}
	base, gridNull := stripDatum(s)
	towgs84 := g.resolveOps(c, id)
	if gridNull {
		// +nadgrids=@null: geographic coordinates are taken as WGS 84 as
		// they are (Web Mercator and its relatives).
		towgs84 = ""
	}
	if towgs84 != "" {
		base = insertBefore(base, "+towgs84="+towgs84)
	}
	c.proj = base
}

// resolveOps finds the grid-free operations from the CRS to WGS 84 and
// returns the +towgs84 terms of the first one, when it is a single
// Helmert step (as PROJ writes in the CRS's PROJ string).
func (g *generator) resolveOps(c *crs, id string) string {
	if c.datumKey == "EPSG:6326" || (c.datumKey == "" && isWGS84Family(c.datum)) {
		c.list = "="
		c.transform = "WGS 84"
		return "0,0,0"
	}
	ops, err := g.operations(id, "EPSG:4326", "discard_missing")
	if err != nil || len(ops) == 0 {
		c.flags += "b"
		return ""
	}
	if len(ops) == 1 && ops[0].name == "" {
		// conversions only: the CRS is on WGS 84
		c.list = "="
		c.transform = "WGS 84"
		return "0,0,0"
	}
	keep, flags := candidates(ops)
	if all, err := g.operations(id, "EPSG:4326", "none"); err == nil && hasGridOp(all) {
		flags += "g"
	}
	c.gops, c.gListFlags = g.gridList(id, "EPSG:4326")
	c.ops = keep
	if c.ops == nil {
		c.ops = []*op{}
	}
	c.listFlags = flags
	c.flags = flags
	onlyBallpark := true
	for _, o := range keep {
		if !o.ballpark {
			onlyBallpark = false
		}
	}
	if onlyBallpark {
		c.flags += "b"
	}
	if len(keep) == 0 {
		return ""
	}
	first := keep[0]
	c.transform = first.code
	if c.transform == "" {
		c.transform = first.name
	}
	switch {
	case first.ballpark:
		return ""
	case len(first.steps) == 0:
		return "0,0,0"
	case len(first.steps) == 1 && !strings.HasPrefix(first.steps[0], "i") &&
		strings.Count(first.steps[0], ",") != 9:
		// a single Helmert (not Molodensky-Badekas, which +towgs84
		// cannot express)
		return first.steps[0]
	}
	return ""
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

var wgs84Re = regexp.MustCompile(`(?i)^(D_)?(World Geodetic System 1984|WGS[ _]?1984|WGS 84)`)

func isWGS84Family(datum string) bool { return wgs84Re.MatchString(datum) }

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
	fmt.Fprintln(w, "# auth\tcode\tkind\tdeprecated\tunit_deg\twest\tsouth\teast\tnorth\tflags\ttransform\tname\talias\tdatum\tdatum_alias\tdatum_key\tops\tgrid_ops\tproj")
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
			clean(c.alias), clean(c.datum), clean(c.datumAlias), c.datumKey, c.list, c.glist, proj}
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
