// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"bufio"
	"compress/gzip"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/go-spatial/proj/internal/registry"
)

// The reference data is written by internal/cmd/genreference from PROJ's
// cs2cs (see that command for the format).

const (
	// projection against PROJ, same datum: 1 mm
	refProjTol = 0.001
	// datum shift (towgs84) against PROJ: 1 mm
	refShiftTol = 0.001
	// round trip through a projection: 1e-9 degrees
	refRoundTrip = 1e-9
)

func readGzLines(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "#") {
			continue
		}
		rows = append(rows, strings.Split(sc.Text(), "\t"))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func atof(t *testing.T, s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// degMetres is the length of a degree of latitude, near enough for
// turning angular errors into metres.
const degMetres = 111320.0

func TestReferenceProjections(t *testing.T) {
	rows := readGzLines(t, "testdata/reference.tsv.gz")
	type crsResult struct {
		ok, built bool
		method    string
	}
	results := map[string]*crsResult{}
	unsupported := map[string]int{}
	var maxErr, maxRT float64
	var maxErrID, maxRTID string
	failures := 0
	skippedInverse := 0
	var maxInv float64
	var maxInvID string
	approxInverse := map[string]bool{}

	for _, r := range rows {
		if r[0] != "P" {
			continue
		}
		id := r[1]
		res := results[id]
		if res == nil {
			res = &crsResult{ok: true}
			results[id] = res
			auth, code, _ := parseCode(id)
			e, _ := registry.LookupInt(auth, code)
			res.method = projTerm(e.Proj, "proj")
		}
		dst, err := Parse(id)
		if err != nil {
			if res.ok {
				unsupported[res.method]++
			}
			res.ok = false
			continue
		}
		res.built = true
		src, err := FromProjString(r[2])
		if err != nil {
			t.Errorf("%s: %s: %v", id, r[2], err)
			res.ok = false
			continue
		}
		projOnly(src, dst)
		tr, err := NewTransformer(src, dst)
		if err != nil {
			t.Fatal(err)
		}
		lon, lat := atof(t, r[3]), atof(t, r[4])
		wx, wy := atof(t, r[5]), atof(t, r[6])
		x, y, err := tr.TransformPoint(lon, lat)
		if err != nil {
			t.Errorf("%s: %v %v: %v", id, lon, lat, err)
			res.ok = false
			failures++
			continue
		}
		toMeter := dst.sys.ToMeter
		e := math.Hypot(x-wx, y-wy) * toMeter
		if e > maxErr {
			maxErr, maxErrID = e, id
		}
		if e > refProjTol {
			if failures < 50 {
				t.Errorf("%s (%s): %v %v -> %.4f %.4f, PROJ %.4f %.4f (%.4g m)", id, res.method, lon, lat, x, y, wx, wy, e)
			}
			failures++
			res.ok = false
			continue
		}
		if r[7] == "*" {
			// PROJ's inverse fails here too (far outside the
			// projection's useful area)
			skippedInverse++
			continue
		}
		bx, by, err := tr.Inverse().TransformPoint(x, y)
		if err != nil {
			t.Errorf("%s: inverse: %v", id, err)
			res.ok = false
			continue
		}
		cosLat := math.Cos(lat * math.Pi / 180)
		// against PROJ's inverse
		ilon, ilat := atof(t, r[7]), atof(t, r[8])
		if d := math.Max(math.Abs(bx-ilon)*cosLat, math.Abs(by-ilat)); d > maxInv {
			maxInv, maxInvID = d, id
		}
		// round trip; methods whose inverse is itself an approximation
		// (in EPSG's formulas and in PROJ) are held to PROJ's closure
		rt := math.Max(math.Abs(bx-lon)*cosLat, math.Abs(by-lat))
		projRT := math.Max(math.Abs(ilon-lon)*cosLat, math.Abs(ilat-lat))
		tol := refRoundTrip
		if projRT > refRoundTrip/2 {
			approxInverse[res.method] = true
			tol = 1.5 * projRT
		} else if rt > maxRT {
			maxRT, maxRTID = rt, id
		}
		if rt > tol {
			t.Errorf("%s (%s): round trip %v %v -> %v %v (%.3g deg; PROJ %.3g)", id, res.method, lon, lat, bx, by, rt, projRT)
			res.ok = false
		}
	}

	// coverage of non-deprecated EPSG projected CRSs
	total, passed := 0, 0
	for _, e := range registry.All() {
		if e.Auth != "EPSG" || e.Kind != registry.Projected || e.Deprecated {
			continue
		}
		total++
		if r := results[e.ID()]; r != nil && r.ok {
			passed++
		}
	}
	esriTotal, esriPassed := 0, 0
	for _, e := range registry.All() {
		if e.Auth != "ESRI" || e.Kind != registry.Projected || e.Deprecated {
			continue
		}
		esriTotal++
		if r := results[e.ID()]; r != nil && r.ok {
			esriPassed++
		}
	}
	var methods []string
	for m, n := range unsupported {
		methods = append(methods, m+"="+strconv.Itoa(n))
	}
	sort.Strings(methods)
	var approx []string
	for m := range approxInverse {
		approx = append(approx, m)
	}
	sort.Strings(approx)
	t.Logf("projections: max error %.3g m (%s), max round trip %.3g deg (%s)", maxErr, maxErrID, maxRT, maxRTID)
	t.Logf("inverse: max difference from PROJ's inverse %.3g deg (%s); %d points where PROJ's inverse fails skipped; methods with approximate inverses (held to PROJ's closure): %s",
		maxInv, maxInvID, skippedInverse, strings.Join(approx, " "))
	t.Logf("EPSG projected CRSs (not deprecated) matching PROJ: %d of %d (%.2f%%)", passed, total, 100*float64(passed)/float64(total))
	t.Logf("ESRI projected CRSs (not deprecated) matching PROJ: %d of %d (%.2f%%)", esriPassed, esriTotal, 100*float64(esriPassed)/float64(esriTotal))
	t.Logf("unsupported methods (CRSs): %s", strings.Join(methods, " "))
	if float64(passed) < 0.99*float64(total) {
		t.Errorf("coverage below 99%%")
	}
}

// TestReferenceDatumShifts compares datum transformations with cs2cs run
// with authority codes and no grids (see internal/cmd/genreference): the
// Transformer must choose the operation PROJ chooses for each point.
func TestReferenceDatumShifts(t *testing.T) {
	rows := readGzLines(t, "testdata/reference.tsv.gz")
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
		n          int
		max        float64
		at         string
		failed     int
		operations map[string]bool
	}
	groups := map[string]*stat{}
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
			tr, _ = NewTransformer(src, dst)
			trs[[2]string{srcID, dstID}] = tr
		}
		st := groups[group]
		if st == nil {
			st = &stat{operations: map[string]bool{}}
			groups[group] = st
		}
		x0, y0 := atof(t, r[4]), atof(t, r[5])
		wx, wy := atof(t, r[6]), atof(t, r[7])
		x, y, err := tr.TransformPoint(x0, y0)
		if err != nil {
			t.Errorf("%s -> %s: %v %v: %v", srcID, dstID, x0, y0, err)
			st.failed++
			continue
		}
		var e float64
		if dst.geog {
			e = math.Hypot(math.Remainder(x-wx, 360)*math.Cos(wy*math.Pi/180), y-wy) * degMetres
		} else {
			e = math.Hypot(x-wx, y-wy) * dst.sys.ToMeter
		}
		if op, ok := tr.OperationAt(x0, y0); ok {
			st.operations[op.Name] = true
		}
		st.n++
		if e > st.max {
			st.max, st.at = e, srcID+" -> "+dstID+" at "+r[4]+" "+r[5]
		}
		if e > refShiftTol {
			op, _ := tr.OperationAt(x0, y0)
			t.Errorf("%s -> %s: %v %v -> %.9f %.9f, PROJ %.9f %.9f (%.3g m, %s)", srcID, dstID, x0, y0, x, y, wx, wy, e, op.Name)
		}
	}
	var names []string
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	for _, g := range names {
		st := groups[g]
		t.Logf("%-16s %5d points, %3d operations used, max difference from cs2cs %.2g m (%s)",
			g, st.n, len(st.operations), st.max, st.at)
	}
}

// TestReferencePivotLists compares the operations built through WGS 84,
// for datums the registry has no direct operation between, with the
// list projinfo gives.
func TestReferencePivotLists(t *testing.T) {
	rows := readGzLines(t, "testdata/reference.tsv.gz")
	same, total := 0, 0
	for _, r := range rows {
		if r[0] != "L" {
			continue
		}
		src, err1 := Parse(r[1])
		dst, err2 := Parse(r[2])
		if err1 != nil || err2 != nil {
			continue
		}
		tr, _ := NewTransformer(src, dst)
		var got []string
		for _, o := range tr.Accuracy().Operations {
			got = append(got, o.Name)
		}
		want := strings.Split(r[3], "|")
		for i := range want {
			// PROJ names the ballpark offset after the two CRSs
			if strings.HasPrefix(want[i], "Ballpark geographic offset") {
				want[i] = "Ballpark geographic offset"
			}
		}
		total++
		if strings.Join(got, "|") == strings.Join(want, "|") {
			same++
			continue
		}
		// the same operations in another order still choose the same
		// operation for every point except where areas and accuracies
		// tie, so report them apart
		g2 := append([]string(nil), got...)
		w2 := append([]string(nil), want...)
		sort.Strings(g2)
		sort.Strings(w2)
		kind := "different operations"
		if strings.Join(g2, "|") == strings.Join(w2, "|") {
			kind = "same operations, other order"
		}
		t.Logf("%s -> %s: %s\n  got:  %s\n  PROJ: %s", r[1], r[2], kind, strings.Join(got, " | "), strings.Join(want, " | "))
	}
	t.Logf("operation lists through WGS 84: %d of %d as PROJ's", same, total)
}

func TestReferenceWKT(t *testing.T) {
	rows := readGzLines(t, "testdata/wkt.tsv.gz")
	ok, total, sameShift := 0, 0, 0
	var maxErr float64
	for _, r := range rows {
		id, flavour, text := r[0], r[1], r[2]
		ref, err := Parse(id)
		if err != nil {
			continue // the CRS itself is not supported
		}
		total++
		c, err := FromWKT(text)
		if err != nil {
			t.Errorf("%s %s: %v\n%s", id, flavour, err, text)
			continue
		}
		// compare at the centre of the area of use, in WGS 84
		area, has := ref.AreaOfUse()
		if !has {
			continue
		}
		cx := (area.MinX + area.MaxX) / 2
		if area.MinX > area.MaxX {
			cx = support180(cx + 180)
		}
		cy := (area.MinY + area.MaxY) / 2
		// the projection, each from its own geographic CRS (the datum
		// shift chosen for a WKT may differ from the registry's: GDAL and
		// Esri pick their own transformation to WGS 84)
		g1, err1 := FromProjString(geographicDef(ref.def))
		g2, err2 := FromProjString(geographicDef(c.def))
		if err1 != nil || err2 != nil {
			t.Errorf("%s %s: %v %v", id, flavour, err1, err2)
			continue
		}
		if projTerm(ref.def, "towgs84") == projTerm(c.def, "towgs84") {
			sameShift++
		}
		projOnly(g1, ref)
		projOnly(g2, c)
		t1, _ := NewTransformer(g1, ref)
		t2, _ := NewTransformer(g2, c)
		x1, y1, err1 := t1.TransformPoint(cx, cy)
		x2, y2, err2 := t2.TransformPoint(cx, cy)
		if err1 != nil || err2 != nil {
			t.Errorf("%s %s: %v %v", id, flavour, err1, err2)
			continue
		}
		e := math.Hypot(x1-x2, y1-y2) * ref.sys.ToMeter
		if e > maxErr {
			maxErr = e
		}
		if e > refProjTol {
			t.Errorf("%s %s: %.4f %.4f, from the registry %.4f %.4f (%.3g m)\n%s\n%s", id, flavour, x2, y2, x1, y1, e, c.ProjString(), ref.ProjString())
			continue
		}
		ok++
	}
	t.Logf("WKT: %d of %d projections match the registry definition (max %.3g m); %d with the registry's datum shift",
		ok, total, maxErr, sameShift)
}

// projOnly gives g the datum of c and drops both CRSs' candidate
// operations, so that a Transformer between them only projects.
func projOnly(g, c *CRS) {
	g.datum = c.datum
	for _, x := range []*CRS{g, c} {
		x.wgsOps, x.wgsGridOps, x.onWGS84, x.datumKey = nil, nil, false, ""
	}
}

// geographicDef is the geographic CRS on the ellipsoid of a PROJ string,
// with its datum terms and Greenwich as prime meridian (as
// internal/cmd/genreference builds it).
func geographicDef(def string) string {
	parts := []string{"+proj=longlat"}
	for _, f := range strings.Fields(def) {
		k := strings.TrimPrefix(strings.SplitN(f, "=", 2)[0], "+")
		switch k {
		case "ellps", "a", "b", "rf", "f", "es", "e", "R", "towgs84", "nadgrids":
			parts = append(parts, f)
		}
	}
	return strings.Join(append(parts, "+no_defs"), " ")
}

func support180(x float64) float64 {
	for x > 180 {
		x -= 360
	}
	return x
}
