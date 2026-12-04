// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

// projDataDir is where the tests look for the proj-data grid files;
// PROJ_GRID_TEST_DIR overrides it. Tests that need it skip without it.
func projDataDir(t testing.TB) string {
	d := os.Getenv("PROJ_GRID_TEST_DIR")
	if d == "" {
		d = "/opt/homebrew/share/proj"
	}
	if _, err := os.Stat(d + "/us_noaa_conus.tif"); err != nil {
		t.Skipf("no proj-data grids in %s (set PROJ_GRID_TEST_DIR)", d)
	}
	return d
}

// cs2cs with the grids of proj-data and this package agree to 1 mm
// (most points to 1e-10 degrees, the precision of the reference).
const refGridTol = 0.001

// TestReferenceGrids compares transformations with the grids of
// proj-data against cs2cs with the same grids (testdata/gridref.tsv.gz,
// written by internal/cmd/genreference -grids).
func TestReferenceGrids(t *testing.T) {
	gs := NewGridSource(projDataDir(t))
	rows := readGzLines(t, "testdata/gridref.tsv.gz")
	crs := map[string]*CRS{}
	get := func(id string) *CRS {
		if c, ok := crs[id]; ok {
			return c
		}
		c, err := Parse(id)
		if err != nil {
			t.Errorf("%s: %v", id, err)
		}
		crs[id] = c
		return c
	}
	trs := map[[2]string]*Transformer{}
	type stat struct {
		n, gridded int
		max        float64
		at         string
		failed     int
	}
	groups := map[string]*stat{}
	sweep := &stat{}
	nGrids := 0
	for _, r := range rows {
		if r[0] != "T" {
			continue
		}
		group, srcID, dstID := r[1], r[2], r[3]
		src, dst := get(srcID), get(dstID)
		if src == nil || dst == nil {
			continue
		}
		tr := trs[[2]string{srcID, dstID}]
		if tr == nil {
			var err error
			if tr, err = NewTransformerWithGrids(src, dst, gs); err != nil {
				t.Fatal(err)
			}
			trs[[2]string{srcID, dstID}] = tr
		}
		st := groups[group]
		if strings.HasPrefix(group, "grid:") {
			if st == nil {
				nGrids++
			}
		}
		if st == nil {
			st = &stat{}
			groups[group] = st
		}
		x0, y0 := atof(t, r[4]), atof(t, r[5])
		wx, wy := atof(t, r[6]), atof(t, r[7])
		x, y, err := tr.TransformPoint(x0, y0)
		if err != nil {
			t.Errorf("%s: %s -> %s: %v %v: %v", group, srcID, dstID, x0, y0, err)
			st.failed++
			continue
		}
		var e float64
		if dst.geog {
			e = math.Hypot(math.Remainder(x-wx, 360)*math.Cos(wy*math.Pi/180), y-wy) * degMetres
		} else {
			e = math.Hypot(x-wx, y-wy) * dst.sys.ToMeter
		}
		op, _ := tr.OperationAt(x0, y0)
		for _, s := range []*stat{st, sweep} {
			if s == sweep && !strings.HasPrefix(group, "grid:") {
				continue
			}
			s.n++
			if len(op.Grids) > 0 {
				s.gridded++
			}
			if e > s.max {
				s.max, s.at = e, group+" "+srcID+" -> "+dstID+" at "+r[4]+" "+r[5]
			}
		}
		if e > refGridTol {
			t.Errorf("%s: %s -> %s: %v %v -> %.10f %.10f, PROJ %.10f %.10f (%.3g m, %s)", group, srcID, dstID, x0, y0, x, y, wx, wy, e, op.Name)
		}
	}
	var names []string
	for g := range groups {
		if !strings.HasPrefix(g, "grid:") {
			names = append(names, g)
		}
	}
	sort.Strings(names)
	for _, g := range names {
		st := groups[g]
		t.Logf("%-20s %5d points, %5d through a grid, max difference from cs2cs %.2g m (%s)", g, st.n, st.gridded, st.max, st.at)
	}
	t.Logf("%-20s %5d points, %5d through a grid, over %d grid operations, max difference from cs2cs %.2g m (%s)",
		"sweep", sweep.n, sweep.gridded, nGrids, sweep.max, sweep.at)
}

// TestGridsUTM10Feet is the NAD83 / UTM 10N (US survey feet) definition of a
// real dataset, from WKT, to WGS 84: cs2cs gives the first result with
// proj-data installed and the second without grids.
func TestGridsUTM10Feet(t *testing.T) {
	const wkt = `PROJCS["NAD83 / UTM zone 10N",GEOGCS["NAD83",DATUM["North_American_Datum_1983",SPHEROID["GRS 1980",6378137,298.257222101,AUTHORITY["EPSG","7019"]],AUTHORITY["EPSG","6269"]],PRIMEM["Greenwich",0],UNIT["Degree",0.0174532925199433]],PROJECTION["Transverse_Mercator"],PARAMETER["latitude_of_origin",0],PARAMETER["central_meridian",-123],PARAMETER["scale_factor",0.9996],PARAMETER["false_easting",1640416.66666667],PARAMETER["false_northing",0],UNIT["US survey foot",0.304800609601219,AUTHORITY["EPSG","9003"]],AXIS["Easting",EAST],AXIS["Northing",NORTH]]`
	src, err := FromWKT(wkt)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := FromEPSG(4326)
	check := func(gs *GridSource, lat, lon float64, grid string) {
		t.Helper()
		tr, err := NewTransformerWithGrids(src, dst, gs)
		if err != nil {
			t.Fatal(err)
		}
		x, y, err := tr.TransformPoint(1786000, 13755000)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(x-lon) > 5e-10 || math.Abs(y-lat) > 5e-10 {
			t.Errorf("got %.9f %.9f, want %.9f %.9f", y, x, lat, lon)
		}
		op, _ := tr.OperationAt(1786000, 13755000)
		if got := strings.Join(op.Grids, " "); got != grid {
			t.Errorf("operation %s reads %q, want %q", op.Name, got, grid)
		}
		if (gs == nil) != tr.Approximate() {
			t.Errorf("Approximate %v with grids %v: %q", tr.Approximate(), gs != nil, tr.Accuracy().Notes)
		}
	}
	check(nil, 37.879202393, -122.495415438, "")
	check(NewGridSource(projDataDir(t)), 37.879203941, -122.495416104, "us_noaa_cnhpgn.tif")
}

// TestGridsTestdata uses the grid file copied into testdata
// (us_noaa_cnhpgn.tif, NOAA, public domain), so it runs without proj-data.
func TestGridsTestdata(t *testing.T) {
	gs := NewGridSource("testdata")
	src, _ := FromEPSG(4269)
	dst, _ := FromEPSG(4326)
	tr, err := NewTransformerWithGrids(src, dst, gs)
	if err != nil {
		t.Fatal(err)
	}
	// cs2cs EPSG:4269 EPSG:4326 with proj-data
	x, y, err := tr.TransformPoint(-122.495415, 37.879202)
	if err != nil {
		t.Fatal(err)
	}
	op, _ := tr.OperationAt(-122.495415, 37.879202)
	if strings.Join(op.Grids, " ") != "us_noaa_cnhpgn.tif" {
		t.Errorf("operation %s with grids %v", op.Name, op.Grids)
	}
	want := [2]float64{-122.4954156667, 37.8792035479}
	if math.Abs(x-want[0]) > 1e-9 || math.Abs(y-want[1]) > 1e-9 {
		t.Errorf("got %.10f %.10f, want %.10f %.10f", x, y, want[0], want[1])
	}
	// the other grids are missing: the Accuracy notes name some of them
	if !tr.Approximate() || !strings.Contains(strings.Join(tr.Accuracy().Notes, " "), "us_noaa_") {
		t.Errorf("missing grids not reported: %q", tr.Accuracy().Notes)
	}
	// outside the grid the best grid-free operation is used, as without
	// grids
	free, _ := NewTransformerWithGrids(src, dst, nil)
	for _, p := range [][2]float64{{-77.0, 38.9}, {-150.0, 61.2}} {
		a, b, err1 := tr.TransformPoint(p[0], p[1])
		c, d, err2 := free.TransformPoint(p[0], p[1])
		if err1 != nil || err2 != nil || a != c || b != d {
			t.Errorf("%v: with the one grid %v %v (%v), without grids %v %v (%v)", p, a, b, err1, c, d, err2)
		}
	}
	// the inverse keeps the grids
	inv := tr.Inverse()
	if inv.Grids() != gs {
		t.Error("Inverse dropped the GridSource")
	}
	lon, lat, err := inv.TransformPoint(x, y)
	if err != nil || math.Abs(lon+122.495415) > 1e-10 || math.Abs(lat-37.879202) > 1e-10 {
		t.Errorf("inverse: %.11f %.11f %v", lon, lat, err)
	}
}

// TestGridsNoSourceUnchanged: without a GridSource the result is the
// grid-free one, whatever the default.
func TestGridsDefaultSource(t *testing.T) {
	src, _ := FromEPSG(4269)
	dst, _ := FromEPSG(4326)
	free, _ := NewTransformer(src, dst)
	SetDefaultGridSource(NewGridSource("testdata"))
	defer SetDefaultGridSource(nil)
	withDefault, _ := NewTransformer(src, dst)
	if withDefault.Grids() == nil {
		t.Fatal("NewTransformer ignored the default GridSource")
	}
	a, b, _ := free.TransformPoint(-122.495415, 37.879202)
	c, d, _ := withDefault.TransformPoint(-122.495415, 37.879202)
	if a == c && b == d {
		t.Error("the default GridSource made no difference")
	}
}

// TestGridsConcurrentAllocs: transformations with grids are safe for
// concurrent use (grids load lazily, once) and do not allocate.
func TestGridsConcurrentAllocs(t *testing.T) {
	src, _ := FromEPSG(4267)
	dst, _ := FromEPSG(4326)
	tr, err := NewTransformerWithGrids(src, dst, NewGridSource(projDataDir(t)))
	if err != nil {
		t.Fatal(err)
	}
	pts := [][2]float64{{-122.4, 37.8}, {-77.0, 38.9}, {-150.0, 61.2}, {-90.1, 29.9}, {-75.7, 45.4}}
	want := make([][2]float64, len(pts))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i, p := range pts {
				x, y, err := tr.TransformPoint(p[0], p[1])
				if err != nil {
					t.Error(err)
				}
				if g == 0 {
					want[i] = [2]float64{x, y}
				}
			}
		}(g)
	}
	wg.Wait()
	for i, p := range pts {
		x, y, _ := tr.TransformPoint(p[0], p[1])
		if x != want[i][0] || y != want[i][1] {
			t.Errorf("%v: %v %v, then %v", p, want[i][0], want[i][1], [2]float64{x, y})
		}
	}
	xy := make([]float64, 0, 2*len(pts))
	for _, p := range pts {
		xy = append(xy, p[0], p[1])
	}
	buf := make([]float64, len(xy))
	if n := testing.AllocsPerRun(100, func() {
		copy(buf, xy)
		if err := tr.Transform(buf); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("Transform with grids: %v allocations per run", n)
	}
}

func BenchmarkTransformGrid(b *testing.B) {
	d := projDataDir(b)
	for _, c := range []struct {
		name, src, dst string
		lon, lat       float64
	}{
		{"NAD83-WGS84-hgridshift", "EPSG:4269", "EPSG:4326", -122.4954, 37.8792},
		{"NAD27-NAD83-hgridshift", "EPSG:4267", "EPSG:4269", -100, 40},
		{"NAD27-WGS84-two-grids", "EPSG:4267", "EPSG:4326", -122.4954, 37.8792},
		{"OSGB36-WGS84-OSTN15", "EPSG:4277", "EPSG:4326", -1.5, 52.5},
		{"HARN-NSRS2011-gridshift", "EPSG:4152", "EPSG:6318", -100, 40},
	} {
		src, _ := Parse(c.src)
		dst, _ := Parse(c.dst)
		tr, err := NewTransformerWithGrids(src, dst, NewGridSource(d))
		if err != nil {
			b.Fatal(err)
		}
		if op, _ := tr.OperationAt(c.lon, c.lat); len(op.Grids) == 0 {
			b.Fatalf("%s: %s reads no grid", c.name, op.Name)
		}
		xy := []float64{c.lon, c.lat}
		buf := make([]float64, 2)
		tr.Transform(append([]float64(nil), xy...)) // load the grids
		b.Run(c.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				buf[0], buf[1] = xy[0], xy[1]
				tr.Transform(buf)
			}
		})
	}
}

// BenchmarkTransformGridMultiNAD83 is BenchmarkTransformShiftMultiNAD83
// (1000 points, WGS 84 to NAD83 / California zone 3) with the grids of
// proj-data: the HPGN grid of California and the inverse iteration.
func BenchmarkTransformGridMultiNAD83(b *testing.B) {
	gs := NewGridSource(projDataDir(b))
	s, _ := FromEPSG(4326)
	d, _ := FromEPSG(2227)
	tr, _ := NewTransformerWithGrids(s, d, gs)
	xy := make([]float64, 2*1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := 0; j < len(xy); j += 2 {
			xy[j], xy[j+1] = -122.4+float64(j)*1e-5, 37.8
		}
		_ = tr.Transform(xy)
	}
}
