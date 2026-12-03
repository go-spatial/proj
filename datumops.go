// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"math"
	"sort"
	"strings"

	"github.com/go-spatial/proj/internal/registry"
	"github.com/go-spatial/proj/support"
)

// This file builds the datum operations a Transformer chooses from, and
// chooses among them per point, in the manner of PROJ's
// proj_create_crs_to_crs (src/crs_to_crs.cpp) and proj_trans
// (src/trans.cpp) with no grid available.

// helmert is one Helmert step in earth-centred coordinates, position
// vector convention, linearised rotation as in PROJ's helmert.cpp.
type helmert struct {
	t     [3]float64 // metres (for Molodensky-Badekas: plus the pivot)
	r     [3]float64 // radians
	m     float64    // scale factor 1 + ppm/1e6
	p     [3]float64 // pivot point (Molodensky-Badekas), else zero
	seven bool
	inv   bool
}

func newHelmert(s registry.Step) helmert {
	h := helmert{t: s.T, m: 1, seven: s.Seven, inv: s.Inverse, p: s.P}
	if s.Seven {
		for i := range h.r {
			h.r[i] = support.ConvertArcsecondsToRadians(s.R[i])
		}
		h.m = 1 + s.S/1e6
		// PROJ folds the pivot into the translation
		for i := range h.t {
			h.t[i] += s.P[i]
		}
	}
	return h
}

func (h *helmert) apply(x, y, z float64) (float64, float64, float64) {
	if !h.seven {
		if h.inv {
			return x - h.t[0], y - h.t[1], z - h.t[2]
		}
		return x + h.t[0], y + h.t[1], z + h.t[2]
	}
	rx, ry, rz := h.r[0], h.r[1], h.r[2]
	if !h.inv {
		x, y, z = x-h.p[0], y-h.p[1], z-h.p[2]
		return h.m*(x-rz*y+ry*z) + h.t[0],
			h.m*(rz*x+y-rx*z) + h.t[1],
			h.m*(-ry*x+rx*y+z) + h.t[2]
	}
	xt, yt, zt := (x-h.t[0])/h.m, (y-h.t[1])/h.m, (z-h.t[2])/h.m
	return xt + rz*yt - ry*zt + h.p[0],
		-rz*xt + yt + rx*zt + h.p[1],
		ry*xt - rx*yt + zt + h.p[2]
}

func (h helmert) inverse() helmert {
	h.inv = !h.inv
	return h
}

// ellipsoid of a geocentric step
type ellps struct{ a, es float64 }

var wgs84Ellps = ellps{wgs84A, wgs84Es}

func (e ellps) same(o ellps) bool {
	return math.Abs(e.a-o.a) <= 1e-6 && math.Abs(e.es-o.es) <= 5e-11
}

// segment is a part of an operation: either earth-centred (geodetic to
// geocentric on in, the steps, back to geodetic on out) or, when not
// geocentric, geographic coordinates kept as they are.
type segment struct {
	geocentric bool
	in, out    ellps
	steps      []helmert
}

func (s segment) inverse() segment {
	r := segment{geocentric: s.geocentric, in: s.out, out: s.in}
	for i := len(s.steps) - 1; i >= 0; i-- {
		r.steps = append(r.steps, s.steps[i].inverse())
	}
	return r
}

// candidate is one operation a Transformer may apply.
type candidate struct {
	name, code string
	acc        float64 // metres, negative when unknown
	area       geoBox  // area of use; world when !area.ok
	ballpark   bool
	offshore   bool
	unknown    bool // area without a name
	priority   bool
	segs       []segment
	nsteps     int // Helmert steps (for ordering)
}

// apply converts geodetic coordinates (radians) through the operation.
func (c *candidate) apply(lam, phi float64) (float64, float64) {
	for i := range c.segs {
		s := &c.segs[i]
		if !s.geocentric {
			continue
		}
		x, y, z := support.GeodeticToGeocentric(lam, phi, 0, s.in.a, s.in.es)
		for j := range s.steps {
			x, y, z = s.steps[j].apply(x, y, z)
		}
		lam, phi, _ = support.GeocentricToGeodetic(x, y, z, s.out.a, s.out.es)
	}
	return lam, phi
}

func (c candidate) inverse() candidate {
	r := c
	r.name = "Inverse of " + c.name
	// PROJ names a reversed ballpark from the other side, not as an inverse
	const bp = "Ballpark geographic offset from "
	if a, b, ok := strings.Cut(strings.TrimPrefix(c.name, bp), " to "); ok && c.ballpark && strings.HasPrefix(c.name, bp) {
		r.name = bp + b + " to " + a
	}
	r.segs = nil
	for i := len(c.segs) - 1; i >= 0; i-- {
		r.segs = append(r.segs, c.segs[i].inverse())
	}
	return r
}

// identity reports whether the operation changes nothing.
func (c *candidate) identity() bool {
	for _, s := range c.segs {
		if s.geocentric && (len(s.steps) > 0 || !s.in.same(s.out)) {
			return false
		}
	}
	return true
}

// fromRegistry turns a registry operation from datum in to datum out
// into a candidate.
func fromRegistry(o *registry.Operation, in, out ellps) candidate {
	c := candidate{name: o.Name, code: o.Code, acc: o.Accuracy, ballpark: o.Ballpark,
		offshore: o.Offshore, unknown: o.UnknownArea, priority: o.Priority}
	if o.HasArea {
		c.area = geoBox{o.West, o.South, o.East, o.North, true}
	}
	s := segment{geocentric: o.Geocentric, in: in, out: out}
	for _, st := range o.Steps {
		s.steps = append(s.steps, newHelmert(st))
	}
	c.nsteps = len(s.steps)
	c.segs = []segment{s}
	return c
}

// concat joins two operations, a then b, merging earth-centred segments
// that meet on the same ellipsoid (PROJ removes the inverse and forward
// geocentric conversions between them from its pipeline).
func concat(a, b candidate) candidate {
	c := candidate{name: a.name + " + " + b.name, ballpark: a.ballpark && b.ballpark,
		nsteps: a.nsteps + b.nsteps}
	if a.acc >= 0 && b.acc >= 0 {
		c.acc = a.acc + b.acc
	} else {
		c.acc = -1
	}
	c.segs = append(append([]segment(nil), a.segs...), b.segs...)
	merged := c.segs[:1]
	for _, s := range c.segs[1:] {
		last := &merged[len(merged)-1]
		switch {
		case !s.geocentric:
			// geographic identity: nothing to do
		case !last.geocentric:
			merged = append(merged, s)
		case last.out.same(s.in):
			last.steps = append(append([]helmert(nil), last.steps...), s.steps...)
			last.out = s.out
		default:
			merged = append(merged, s)
		}
	}
	c.segs = merged
	// area of use: the intersection; it keeps the name of the smaller
	// one when one holds the other (ConcatenatedOperation in PROJ)
	switch {
	case !a.area.ok:
		c.area, c.offshore, c.unknown = b.area, b.offshore, b.unknown
	case !b.area.ok:
		c.area, c.offshore, c.unknown = a.area, a.offshore, a.unknown
	case a.area.contains(b.area):
		c.area, c.offshore, c.unknown = b.area, b.offshore, b.unknown
	case b.area.contains(a.area):
		c.area, c.offshore, c.unknown = a.area, a.offshore, a.unknown
	default:
		c.area, _ = a.area.intersection(b.area)
		c.unknown = true
	}
	return c
}

// geoBox is a longitude and latitude rectangle in degrees; w > e when it
// crosses the antimeridian. ok is false for the whole world.
type geoBox struct {
	w, s, e, n float64
	ok         bool
}

var worldBox = geoBox{-180, -90, 180, 90, false}

func (b geoBox) full() geoBox {
	if !b.ok {
		return worldBox
	}
	return b
}

// lonIntervals returns the longitude range as one or two intervals in
// [-180, 180].
func (b geoBox) lonIntervals() [][2]float64 {
	if b.w <= b.e {
		return [][2]float64{{b.w, b.e}}
	}
	return [][2]float64{{b.w, 180}, {-180, b.e}}
}

func (b geoBox) intersects(o geoBox) bool {
	_, ok := b.intersection(o)
	return ok
}

// intersection of two rectangles (as PROJ's GeographicBoundingBox).
func (b geoBox) intersection(o geoBox) (geoBox, bool) {
	if !b.ok {
		return o, true
	}
	if !o.ok {
		return b, true
	}
	s, n := math.Max(b.s, o.s), math.Min(b.n, o.n)
	if s > n {
		return geoBox{}, false
	}
	var parts [][2]float64
	for _, x := range b.lonIntervals() {
		for _, y := range o.lonIntervals() {
			lo, hi := math.Max(x[0], y[0]), math.Min(x[1], y[1])
			if lo <= hi {
				parts = append(parts, [2]float64{lo, hi})
			}
		}
	}
	switch len(parts) {
	case 0:
		return geoBox{}, false
	case 1:
		return geoBox{parts[0][0], s, parts[0][1], n, true}, true
	}
	// two pieces: one ends at 180, the other starts at -180
	sort.Slice(parts, func(i, j int) bool { return parts[i][0] > parts[j][0] })
	if parts[0][1] == 180 && parts[1][0] == -180 {
		return geoBox{parts[0][0], s, parts[1][1], n, true}, true
	}
	// disjoint pieces: keep the larger, as a rectangle cannot hold both
	if parts[0][1]-parts[0][0] >= parts[1][1]-parts[1][0] {
		return geoBox{parts[0][0], s, parts[0][1], n, true}, true
	}
	return geoBox{parts[1][0], s, parts[1][1], n, true}, true
}

func (b geoBox) contains(o geoBox) bool {
	if !b.ok {
		return true
	}
	if !o.ok {
		return false
	}
	if o.s < b.s || o.n > b.n {
		return false
	}
	for _, y := range o.lonIntervals() {
		in := false
		for _, x := range b.lonIntervals() {
			if y[0] >= x[0] && y[1] <= x[1] {
				in = true
			}
		}
		if !in {
			return false
		}
	}
	return true
}

// pseudoArea is PROJ's getPseudoArea: longitude span in radians times
// the difference of the sines of the latitudes.
func (b geoBox) pseudoArea() float64 {
	b = b.full()
	w, e := b.w, b.e
	if w > e {
		e += 360
	}
	return (e - w) * support.DegToRad * (math.Sin(b.n*support.DegToRad) - math.Sin(b.s*support.DegToRad))
}

// datumSide is what a CRS brings to a datum transformation.
type sideKind int

const (
	sideUnknown  sideKind = iota // no relation to WGS 84 known
	sideWGS84                    // on WGS 84 (or a null grid)
	sideList                     // registry candidates to WGS 84
	sideExplicit                 // a +towgs84 or TOWGS84 of its own
)

type datumSide struct {
	kind sideKind
	list *registry.OpList
	key  string
	e    ellps
	area geoBox
}

func (c *CRS) side() datumSide {
	d := datumSide{e: ellps{c.datum.a, c.datum.es}, key: c.datumKey}
	if c.area != nil {
		d.area = geoBox{c.area.MinX, c.area.MinY, c.area.MaxX, c.area.MaxY, true}
	}
	switch {
	case c.datum.nullGrid:
		d.kind = sideWGS84
		d.e = wgs84Ellps
	case c.onWGS84:
		d.kind = sideWGS84
	case c.wgsOps != nil && len(c.wgsOps.Ops) == 0:
		// every candidate was left out
	case c.wgsOps != nil:
		d.kind = sideList
		d.list = c.wgsOps
	case c.datum.kind == datumHelmert:
		d.kind = sideExplicit
	}
	return d
}

// explicitOp is the CRS's own +towgs84 as an operation to WGS 84.
func (c *CRS) explicitOp() candidate {
	s := segment{geocentric: true, in: ellps{c.datum.a, c.datum.es}, out: wgs84Ellps}
	p := c.datum.p
	h := helmert{t: [3]float64{p[0], p[1], p[2]}, m: 1}
	if c.datum.sevenP {
		h.seven = true
		h.r = [3]float64{p[3], p[4], p[5]}
		h.m = p[6]
	}
	if h.seven || h.t != [3]float64{} {
		s.steps = []helmert{h}
	}
	name := "+towgs84"
	return candidate{name: name, acc: -1, segs: []segment{s}, nsteps: len(s.steps)}
}

// listOps returns the candidates of a registry list, from datum in to
// datum out.
func listOps(l *registry.OpList, in, out ellps) []candidate {
	var r []candidate
	for _, o := range l.Ops {
		r = append(r, fromRegistry(o, in, out))
	}
	return r
}

func invertAll(l []candidate) []candidate {
	r := make([]candidate, len(l))
	for i := range l {
		r[i] = l[i].inverse()
	}
	return r
}

// operations returns the candidates from src to dst, in PROJ's order,
// and whether a datum transformation is involved at all. It returns
// ok false when either datum is unknown.
func operations(src, dst *CRS) (cands []candidate, ok bool) {
	s, d := src.side(), dst.side()
	switch {
	case s.kind == sideUnknown || d.kind == sideUnknown:
		return nil, false
	case s.kind == sideExplicit && d.kind == sideExplicit:
		if src.datum.sameAs(&dst.datum) {
			return nil, true
		}
		return single(concat(src.explicitOp(), dst.explicitOp().inverse())), true
	case s.kind == sideWGS84 && d.kind == sideWGS84:
		return nil, true
	case s.kind == sideList && d.kind == sideList && s.key != "" && s.key == d.key:
		return nil, true
	}

	// operations of each side to WGS 84
	var a, b []candidate
	switch s.kind {
	case sideWGS84:
	case sideList:
		a = listOps(s.list, s.e, wgs84Ellps)
	case sideExplicit:
		a = []candidate{src.explicitOp()}
	}
	switch d.kind {
	case sideWGS84:
	case sideList:
		b = listOps(d.list, d.e, wgs84Ellps)
	case sideExplicit:
		b = []candidate{dst.explicitOp()}
	}
	switch {
	case b == nil:
		return a, true
	case a == nil:
		return invertAll(b), true
	case s.kind == sideList && d.kind == sideList:
		if l, rev, ok := registry.DatumPair(s.key, d.key); ok {
			if rev {
				return invertAll(listOps(l, d.e, s.e)), true
			}
			return listOps(l, s.e, d.e), true
		}
		return pivot(a, b, s.area, d.area), true
	case len(a) == 1:
		// an explicit source: its operation then each of the target's
		var r []candidate
		for _, y := range b {
			r = append(r, concat(a[0], y.inverse()))
		}
		return r, true
	default:
		var r []candidate
		for _, x := range a {
			r = append(r, concat(x, b[0].inverse()))
		}
		return r, true
	}
}

func single(c candidate) []candidate { return []candidate{c} }

// pivot builds the operations through WGS 84 between two datums that
// the database does not link directly, as PROJ's
// findsOpsInRegistryWithIntermediate does with WGS 84 as the
// intermediate: every pair of operations whose areas meet, filtered by
// and sorted for the area of interest (the smaller of the two CRS
// areas), followed by a ballpark offset unless one operation covers the
// whole area of interest.
func pivot(a, b []candidate, areaA, areaB geoBox) []candidate {
	aoi := areaA
	switch {
	case !areaA.ok:
		aoi = areaB
	case areaB.ok && areaB.pseudoArea() <= areaA.pseudoArea():
		aoi = areaB
	}
	type item struct {
		c    candidate
		area float64
	}
	var items []item
	for _, x := range a {
		if x.ballpark {
			continue
		}
		for _, y := range b {
			if y.ballpark || !x.area.intersects(y.area) {
				continue
			}
			c := concat(x, y.inverse())
			if aoi.ok && !c.area.intersects(aoi) {
				continue
			}
			ar := c.area.pseudoArea()
			if aoi.ok {
				if i, ok := c.area.intersection(aoi); ok {
					ar = i.pseudoArea()
				}
			}
			items = append(items, item{c, ar})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		x, y := &items[i], &items[j]
		if (x.c.acc >= 0) != (y.c.acc >= 0) {
			return x.c.acc >= 0
		}
		if x.area > 0 && x.area != y.area {
			return x.area > y.area
		}
		if x.area <= 0 && y.area > 0 {
			return false
		}
		if x.c.acc >= 0 && x.c.acc != y.c.acc {
			return x.c.acc < y.c.acc
		}
		// fewer PROJ pipeline steps first (a null transformation adds
		// none): counted here as Helmert steps
		if x.c.nsteps != y.c.nsteps {
			return x.c.nsteps < y.c.nsteps
		}
		if len(x.c.name) != len(y.c.name) {
			return len(x.c.name) < len(y.c.name)
		}
		return x.c.name > y.c.name
	})
	var r []candidate
	covered := false
	for _, it := range items {
		r = append(r, it.c)
		if it.c.area.contains(aoi) {
			covered = true
		}
	}
	if !covered || len(r) == 0 {
		r = append(r, candidate{name: "Ballpark geographic offset", acc: -1, ballpark: true, unknown: false,
			segs: []segment{{}}})
	}
	return r
}

// prepared is a candidate with its area of use in source and target
// coordinates, as PROJ's PJCoordOperation. A candidate whose area
// crosses the antimeridian gives two.
type prepared struct {
	c          *candidate
	box        [4]float64 // min x, min y, max x, max y in source coordinates
	pseudoArea float64
	rivals     []int32 // see chooser
}

// boxIn returns the area in the CRS's coordinates (the coordinates a
// Transformer takes), from the edges of the rectangle sampled at 21
// points each, as PROJ's reproject_bbox does. ok is false when no point
// could be converted.
func (c *CRS) boxIn(g geoBox) (box [4]float64, ok bool) {
	if !g.ok {
		inf := math.Inf(1)
		return [4]float64{-inf, -inf, inf, inf}, true
	}
	box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	const n = 20
	add := func(lon, lat float64) {
		x, y, err := c.fromLonLat(lon, lat)
		if err != nil || math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			return
		}
		box[0], box[1] = math.Min(box[0], x), math.Min(box[1], y)
		box[2], box[3] = math.Max(box[2], x), math.Max(box[3], y)
		ok = true
	}
	for j := 0; j <= n; j++ {
		lon := g.w + float64(j)*(g.e-g.w)/n
		lat := g.s + float64(j)*(g.n-g.s)/n
		add(lon, g.s)
		add(lon, g.n)
		add(g.w, lat)
		add(g.e, lat)
	}
	return box, ok
}

// fromLonLat converts Greenwich longitude and latitude in degrees to the
// CRS's coordinates. For a geographic CRS the longitude is not wrapped,
// as in PROJ's conversion from a longitude and latitude CRS.
func (c *CRS) fromLonLat(lon, lat float64) (float64, float64, error) {
	if c.conv != nil {
		return c.fromGeodetic(lon*support.DegToRad, lat*support.DegToRad)
	}
	x := lon - c.sys.FromGreenwich*support.RadToDeg
	y := lat
	if c.axisSwap {
		v := [2]float64{x, y}
		x = c.axisSign[0] * v[c.axisIndex[0]]
		y = c.axisSign[1] * v[c.axisIndex[1]]
	}
	return x, y, nil
}

// prepare reprojects the candidates' areas into src (and checks them in
// dst, as PROJ drops an operation whose area cannot be expressed on
// either side).
func prepare(cands []candidate, src, dst *CRS) []prepared {
	var out []prepared
	for i := range cands {
		c := &cands[i]
		g := c.area
		parts := []geoBox{g}
		if g.ok && g.w > g.e {
			parts = []geoBox{{g.w, g.s, 180, g.n, true}, {-180, g.s, g.e, g.n, true}}
		}
		for _, p := range parts {
			box, ok1 := src.boxIn(p)
			_, ok2 := dst.boxIn(p)
			if !ok1 || !ok2 {
				continue
			}
			out = append(out, prepared{c: c, box: box, pseudoArea: p.pseudoArea()})
		}
	}
	return out
}

// chooser picks the operation for a point as PROJ's
// pj_get_suggested_operation does: among the operations whose area (in
// source coordinates) holds the point, the one with the best accuracy;
// on equal accuracy the one with the smaller area, unless that would
// trade a named area for an unnamed one or the current choice is a
// priority operation; never an offshore one in place of another. With no
// operation holding the point, the first one (all need no grid).
type chooser struct {
	ops     []prepared
	lonAxis int // coordinate normalised as longitude (geographic source), or -1
}

func normalizeLongitude(x float64) float64 {
	if x > 180 {
		x -= 360
		if x > 180 {
			x = math.Mod(x+180, 360) - 180
		}
	} else if x < -180 {
		x += 360
		if x < -180 {
			x = math.Mod(x+180, 360) - 180
		}
	}
	return x
}

func (ch *chooser) holds(i int, x, y float64) bool {
	b := &ch.ops[i].box
	if x >= b[0] && y >= b[1] && x <= b[2] && y <= b[3] {
		return true
	}
	switch ch.lonAxis {
	case 0:
		if y >= b[1] && y <= b[3] {
			nx := normalizeLongitude(x)
			return nx >= b[0] && nx <= b[2]
		}
	case 1:
		if x >= b[0] && x <= b[2] {
			ny := normalizeLongitude(y)
			return ny >= b[1] && ny <= b[3]
		}
	}
	return false
}

// better reports whether operation j replaces the current choice i.
func (ch *chooser) better(j, i int, bestAcc float64) bool {
	a, b := &ch.ops[j], &ch.ops[i]
	return ((a.c.acc >= 0 && a.c.acc < bestAcc) ||
		(a.c.acc == bestAcc && a.pseudoArea < b.pseudoArea &&
			!(a.c.unknown && !b.c.unknown) && !b.c.priority)) &&
		!a.c.offshore
}

// full runs PROJ's selection over every operation.
func (ch *chooser) full(x, y float64) int {
	best := -1
	bestAcc := math.MaxFloat64
	for i := range ch.ops {
		if !ch.holds(i, x, y) {
			continue
		}
		if best < 0 || ch.better(i, best, bestAcc) {
			best = i
			bestAcc = ch.ops[i].c.acc
		}
	}
	if best < 0 {
		return 0
	}
	return best
}

// setRivals records, for each operation i, the operations that could
// change the choice when the point lies in i's area: those whose areas
// meet i's and that either come before i and are not replaced by i, or
// come after i and could replace it. When the point is in i's area and in
// none of its rivals' areas, i is PROJ's choice (whatever was chosen
// before i, i replaces it; nothing after i replaces i), which is what
// pick tests first.
func (ch *chooser) setRivals() {
	meet := func(a, b *[4]float64) bool {
		return a[0] <= b[2] && b[0] <= a[2] && a[1] <= b[3] && b[1] <= a[3]
	}
	for i := range ch.ops {
		var r []int32
		for j := range ch.ops {
			if j == i || !meet(&ch.ops[i].box, &ch.ops[j].box) {
				continue
			}
			if (j < i && !ch.better(i, j, ch.ops[j].c.acc)) || (j > i && ch.better(j, i, ch.ops[i].c.acc)) {
				r = append(r, int32(j))
			}
		}
		ch.ops[i].rivals = r
	}
}

// pick returns the operation for (x, y), testing the last one used
// first.
func (ch *chooser) pick(x, y float64, last *int32) int {
	i := int(*last)
	if i >= 0 && i < len(ch.ops) {
		b := &ch.ops[i].box
		if x >= b[0] && y >= b[1] && x <= b[2] && y <= b[3] && ch.plainLon(x, y) {
			alone := true
			for _, j := range ch.ops[i].rivals {
				if ch.holds(int(j), x, y) {
					alone = false
					break
				}
			}
			if alone {
				return i
			}
		}
	}
	i = ch.full(x, y)
	*last = int32(i)
	return i
}

// plainLon reports whether the longitude needs no normalisation, so that
// the rivals computed from the plain boxes are complete.
func (ch *chooser) plainLon(x, y float64) bool {
	switch ch.lonAxis {
	case 0:
		return x >= -180 && x <= 180
	case 1:
		return y >= -180 && y <= 180
	}
	return true
}

// description of a candidate for Accuracy and OperationAt
func (c *candidate) info() Operation {
	o := Operation{Name: c.name, Code: c.code, Accuracy: c.acc, Ballpark: c.ballpark}
	if c.area.ok {
		o.Area = Bounds{c.area.w, c.area.s, c.area.e, c.area.n}
		o.HasArea = true
	}
	if strings.HasPrefix(c.name, "Inverse of ") && c.code != "" && !strings.HasPrefix(c.code, "INVERSE(") {
		if auth, code, ok := strings.Cut(c.code, ":"); ok {
			o.Code = "INVERSE(" + auth + "):" + code
		}
	}
	return o
}
