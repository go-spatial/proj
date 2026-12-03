// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"errors"
	"math"

	"github.com/go-spatial/proj/core"
	"github.com/go-spatial/proj/support"
)

// Transformer converts coordinates from one CRS to another.
//
// The path is: inverse projection of the source (or the source's
// longitude and latitude), then, when the datums differ, a datum shift
// through earth-centred coordinates using each side's +towgs84 (3 or 7
// parameter Helmert), then the forward projection of the target. No grid
// shift is ever applied; Accuracy reports when one was skipped. The WGS 84
// and NAD83 datum families are treated as coincident.
//
// Heights are not carried: input points are taken at height 0 on the
// source ellipsoid, as cs2cs does with two-dimensional input.
//
// A Transformer is immutable and safe for concurrent use; Transform does
// not allocate and takes no locks.
type Transformer struct {
	src, dst *CRS
	shift    bool
	acc      Accuracy
}

// Accuracy describes how far a Transformer is from PROJ's best
// transformation between the same two systems.
type Accuracy struct {
	// Approximate is true when the result may differ from PROJ's best
	// transformation by more than the projection arithmetic: a grid
	// shift was skipped, a datum is not known in terms of WGS 84 (so no
	// shift was applied), or the best transformation is one that cannot
	// be written as a Helmert transformation. Helmert transformations
	// themselves are typically good to a few metres.
	Approximate bool
	// DatumShift is true when a Helmert datum shift is applied.
	DatumShift bool
	// Notes say why the result is approximate.
	Notes []string
}

// Errors returned by Transform for individual points.
var (
	// ErrOddLength: the coordinate slice does not hold whole points.
	ErrOddLength = errors.New("proj: coordinate slice length must be even")
	// ErrLatitude: a latitude beyond the poles.
	ErrLatitude = errors.New("proj: latitude out of range")
)

// NewTransformer returns a Transformer from src to dst.
func NewTransformer(src, dst *CRS) (*Transformer, error) {
	if src == nil || dst == nil {
		return nil, errors.New("proj: nil CRS")
	}
	t := &Transformer{src: src, dst: dst}
	sd, dd := &src.datum, &dst.datum

	switch {
	case sd.kind == datumUnknown && dd.kind == datumUnknown:
		if math.Abs(sd.a-dd.a) > 1e-6 || math.Abs(sd.es-dd.es) > 5e-11 || sd.grids != dd.grids {
			t.acc.Approximate = true
			t.acc.Notes = append(t.acc.Notes, "datums of both systems unknown in terms of WGS 84; no datum shift applied")
		}
	case sd.kind == datumUnknown || dd.kind == datumUnknown:
		t.acc.Approximate = true
		for _, c := range []*CRS{src, dst} {
			if c.datum.kind == datumUnknown {
				t.acc.Notes = append(t.acc.Notes, "datum of "+c.label()+" unknown in terms of WGS 84; no datum shift applied")
				t.acc.Notes = append(t.acc.Notes, c.notes...)
			}
		}
	case sd.sameAs(dd):
		// same datum: no shift, nothing to report
	default:
		t.shift = true
		t.acc.DatumShift = true
		for _, c := range []*CRS{src, dst} {
			if len(c.notes) > 0 {
				t.acc.Approximate = true
				t.acc.Notes = append(t.acc.Notes, c.notes...)
			}
		}
	}
	return t, nil
}

func (c *CRS) label() string {
	if c.id != "" {
		return c.id
	}
	return c.name
}

// Source returns the source CRS.
func (t *Transformer) Source() *CRS { return t.src }

// Target returns the target CRS.
func (t *Transformer) Target() *CRS { return t.dst }

// Accuracy reports how the transformation relates to PROJ's best one.
func (t *Transformer) Accuracy() Accuracy {
	a := t.acc
	a.Notes = append([]string(nil), t.acc.Notes...)
	return a
}

// Approximate is Accuracy().Approximate.
func (t *Transformer) Approximate() bool { return t.acc.Approximate }

// Inverse returns the Transformer in the other direction.
func (t *Transformer) Inverse() *Transformer {
	inv, _ := NewTransformer(t.dst, t.src)
	return inv
}

// Transform converts the points in xy in place. xy holds x0, y0, x1, y1,
// ...: longitude and latitude in degrees for geographic systems, easting
// and northing in the system's unit for projected ones (see CRS for the
// axis order). A point that cannot be converted is set to NaN, NaN and the
// others are still converted; the first error is returned.
func (t *Transformer) Transform(xy []float64) error {
	if len(xy)%2 != 0 {
		return ErrOddLength
	}
	var first error
	for i := 0; i < len(xy); i += 2 {
		x, y, err := t.point(xy[i], xy[i+1])
		if err != nil {
			if first == nil {
				first = err
			}
			x, y = math.NaN(), math.NaN()
		}
		xy[i], xy[i+1] = x, y
	}
	return first
}

// TransformPoint converts one point.
func (t *Transformer) TransformPoint(x, y float64) (float64, float64, error) {
	return t.point(x, y)
}

func (t *Transformer) point(x, y float64) (float64, float64, error) {
	lam, phi, err := t.src.toGeodetic(x, y)
	if err != nil {
		return 0, 0, err
	}
	if t.shift {
		gx, gy, gz := t.src.datum.toWGS84(lam, phi)
		lam, phi = t.dst.datum.fromWGS84(gx, gy, gz)
	}
	return t.dst.fromGeodetic(lam, phi)
}

// toGeodetic returns Greenwich longitude and latitude in radians.
func (c *CRS) toGeodetic(x, y float64) (float64, float64, error) {
	if c.conv != nil {
		lp, err := c.conv.Inv(core.CoordXY{X: x, Y: y})
		return lp.Lam, lp.Phi, err
	}
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return 0, 0, ErrLatitude
	}
	if c.axisSwap {
		var v [2]float64
		v[c.axisIndex[0]] = c.axisSign[0] * x
		v[c.axisIndex[1]] = c.axisSign[1] * y
		x, y = v[0], v[1]
	}
	lam := x*support.DegToRad + c.sys.FromGreenwich
	phi := y * support.DegToRad
	if math.Abs(phi) > math.Pi/2+1e-12 {
		return 0, 0, ErrLatitude
	}
	return lam, phi, nil
}

// fromGeodetic is the inverse of toGeodetic.
func (c *CRS) fromGeodetic(lam, phi float64) (float64, float64, error) {
	if c.conv != nil {
		xy, err := c.conv.Fwd(core.CoordLP{Lam: lam, Phi: phi})
		return xy.X, xy.Y, err
	}
	x := support.Adjlon(lam-c.sys.FromGreenwich) * support.RadToDeg
	y := phi * support.RadToDeg
	if c.axisSwap {
		v := [2]float64{x, y}
		x = c.axisSign[0] * v[c.axisIndex[0]]
		y = c.axisSign[1] * v[c.axisIndex[1]]
	}
	return x, y, nil
}

// ErrNoValidPoints is returned by TransformBounds when no sampled point
// of the rectangle could be transformed.
var ErrNoValidPoints = errors.New("proj: no point of the bounds could be transformed")

// TransformBounds transforms a rectangle in the source CRS into the
// smallest rectangle in the target CRS that holds it, in the manner of
// PROJ's proj_trans_bounds: each edge is densified with densify extra
// points (21 when densify is 0), every point is transformed, and points
// that fail are left out.
//
// For a geographic source, MinX greater than MaxX means the rectangle
// crosses the antimeridian. For a geographic target the result does the
// same when that gives the smaller rectangle, and a pole inside the
// source rectangle extends the result to that pole and to all
// longitudes.
func (t *Transformer) TransformBounds(b Bounds, densify int) (Bounds, error) {
	if densify < 0 {
		return Bounds{}, errors.New("proj: densify must not be negative")
	}
	if densify == 0 {
		densify = 21
	}
	if t.src.geog && b.MinX > b.MaxX {
		b.MaxX += 360
	}
	n := densify + 1 // segments per edge
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	// For a geographic target the longitudes are followed round the ring
	// and unwrapped, so that consecutive points never jump by more than
	// half a turn. The unwrapped range tells a rectangle that crosses the
	// antimeridian from one that spans most of the globe.
	var prev, lo, hi float64
	valid := 0
	add := func(x, y float64) {
		if t.src.geog && x > 180 {
			x -= 360
		}
		ox, oy, err := t.point(x, y)
		if err != nil || math.IsNaN(ox) || math.IsNaN(oy) || math.IsInf(ox, 0) || math.IsInf(oy, 0) {
			return
		}
		minX, maxX = math.Min(minX, ox), math.Max(maxX, ox)
		minY, maxY = math.Min(minY, oy), math.Max(maxY, oy)
		if t.dst.geog {
			u := ox
			if valid > 0 {
				u = prev + math.Remainder(ox-prev, 360)
				lo, hi = math.Min(lo, u), math.Max(hi, u)
			} else {
				lo, hi = u, u
			}
			prev = u
		}
		valid++
	}
	edge := func(x0, y0, x1, y1 float64) {
		for i := 0; i < n; i++ {
			f := float64(i) / float64(n)
			add(x0+f*(x1-x0), y0+f*(y1-y0))
		}
	}
	edge(b.MinX, b.MinY, b.MaxX, b.MinY) // bottom, left to right
	edge(b.MaxX, b.MinY, b.MaxX, b.MaxY) // right, bottom to top
	edge(b.MaxX, b.MaxY, b.MinX, b.MaxY) // top, right to left
	edge(b.MinX, b.MaxY, b.MinX, b.MinY) // left, top to bottom
	if valid == 0 {
		return Bounds{}, ErrNoValidPoints
	}
	out := Bounds{minX, minY, maxX, maxY}
	if !t.dst.geog {
		return out, nil
	}
	switch {
	case hi-lo >= 360:
		out.MinX, out.MaxX = -180, 180
	case hi-lo < maxX-minX:
		// crosses the antimeridian: MinX is greater than MaxX
		out.MinX = lo - 360*math.Floor((lo+180)/360)
		out.MaxX = hi - 360*math.Ceil((hi-180)/360)
	}
	// poles inside the source rectangle
	inv := t.Inverse()
	for _, lat := range []float64{90, -90} {
		x, y, err := inv.point(0, lat)
		if err != nil || math.IsNaN(x) {
			continue
		}
		if t.src.geog && x < b.MinX {
			x += 360
		}
		if x >= b.MinX && x <= b.MaxX && y >= b.MinY && y <= b.MaxY {
			out.MinX, out.MaxX = -180, 180
			if lat > 0 {
				out.MaxY = 90
			} else {
				out.MinY = -90
			}
		}
	}
	return out, nil
}
