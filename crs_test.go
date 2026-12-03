// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Expected values from PROJ 9.9 cs2cs between the registry PROJ strings.
func TestTransformerBasic(t *testing.T) {
	tests := []struct {
		src, dst string
		in, out  [2]float64
		shift    bool
	}{
		{"EPSG:4326", "EPSG:2229", [2]float64{-118.25, 34.05}, [2]float64{6485936.669756, 1840672.317856}, false},
		{"EPSG:4326", "EPSG:27700", [2]float64{-0.1278, 51.5074}, [2]float64{530028.746949, 180380.094251}, true},
		{"EPSG:4326", "EPSG:3857", [2]float64{-0.1278, 51.5074}, [2]float64{-14226.630923, 6711542.475588}, false},
		{"EPSG:4326", "EPSG:32633", [2]float64{15, 50}, [2]float64{500000.000000, 5538630.702867}, false},
		{"EPSG:4326", "EPSG:5514", [2]float64{15, 50}, [2]float64{-703017.435907, -1058153.575987}, true},
		{"EPSG:4326", "EPSG:2065", [2]float64{15, 50}, [2]float64{1058147.274049, 703011.881903}, true},
	}
	for _, tt := range tests {
		src, err := Parse(tt.src)
		if !assert.NoError(t, err, tt.src) {
			continue
		}
		dst, err := Parse(tt.dst)
		if !assert.NoError(t, err, tt.dst) {
			continue
		}
		tr, err := NewTransformer(src, dst)
		if !assert.NoError(t, err) {
			continue
		}
		assert.Equal(t, tt.shift, tr.Accuracy().DatumShift, tt.dst)
		xy := []float64{tt.in[0], tt.in[1]}
		assert.NoError(t, tr.Transform(xy), tt.dst)
		assert.InDelta(t, tt.out[0], xy[0], 0.001, tt.dst)
		assert.InDelta(t, tt.out[1], xy[1], 0.001, tt.dst)

		// Points are taken at height 0 in both directions (as PROJ does
		// for two-dimensional input), so a round trip through a datum
		// shift with rotations or scale does not close exactly: the
		// height change of the shift is dropped. The error is about a
		// millimetre.
		tol := 1e-9
		if tt.shift {
			tol = 1e-7
		}
		assert.NoError(t, tr.Inverse().Transform(xy), tt.dst)
		assert.InDelta(t, tt.in[0], xy[0], tol, tt.dst)
		assert.InDelta(t, tt.in[1], xy[1], tol, tt.dst)
	}
}

func TestTransformFailedPoint(t *testing.T) {
	src, _ := FromEPSG(4326)
	dst, _ := FromEPSG(3857)
	tr, _ := NewTransformer(src, dst)
	xy := []float64{0, 0, 0, 95, 1, 1}
	err := tr.Transform(xy)
	assert.Error(t, err)
	assert.True(t, math.IsNaN(xy[2]) && math.IsNaN(xy[3]))
	assert.False(t, math.IsNaN(xy[4]))
	assert.Equal(t, ErrOddLength, tr.Transform([]float64{1}))
}

func TestTransformAllocs(t *testing.T) {
	src, _ := FromEPSG(4326)
	dst, _ := FromEPSG(27700)
	tr, _ := NewTransformer(src, dst)
	xy := []float64{-0.1278, 51.5074, -2, 53}
	n := testing.AllocsPerRun(100, func() {
		xy[0], xy[1], xy[2], xy[3] = -0.1278, 51.5074, -2, 53
		_ = tr.Transform(xy)
	})
	assert.Equal(t, 0.0, n)
}

func TestParse(t *testing.T) {
	for _, s := range []string{"EPSG:4326", "epsg:4326", "4326", "urn:ogc:def:crs:EPSG::4326", "EPSG::4326"} {
		c, err := Parse(s)
		if assert.NoError(t, err, s) {
			assert.Equal(t, "EPSG:4326", c.ID(), s)
			assert.True(t, c.IsGeographic())
		}
	}
	c, err := Parse("ESRI:102100")
	if assert.NoError(t, err) {
		assert.False(t, c.IsGeographic())
	}
	_, err = Parse("EPSG:1")
	assert.ErrorIs(t, err, ErrUnknownCRS)
	_, err = Parse("+proj=utm +zone=33 +datum=WGS84")
	assert.NoError(t, err)
}

func TestTransformBounds(t *testing.T) {
	tr := func(src, dst int) *Transformer {
		s, err := FromEPSG(src)
		if err != nil {
			t.Fatal(err)
		}
		d, err := FromEPSG(dst)
		if err != nil {
			t.Fatal(err)
		}
		x, err := NewTransformer(s, d)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}

	// UTM 33N: the bounds of a geographic box hold every transformed
	// point of a fine grid over it.
	b, err := tr(4326, 32633).TransformBounds(Bounds{12, 46, 18, 55}, 0)
	if assert.NoError(t, err) {
		fwd := tr(4326, 32633)
		for x := 12.0; x <= 18; x += 0.25 {
			for y := 46.0; y <= 55; y += 0.25 {
				px, py, err := fwd.TransformPoint(x, y)
				assert.NoError(t, err)
				assert.True(t, px >= b.MinX-0.01 && px <= b.MaxX+0.01 && py >= b.MinY-0.01 && py <= b.MaxY+0.01,
					"%v %v -> %v %v outside %+v", x, y, px, py, b)
			}
		}
		// the widest point of the box is on the bottom edge
		assert.InDelta(t, b.MinX, 500000-6*111320*math.Cos(46*math.Pi/180)/2*0.9996, 3000)
	}

	// NSIDC polar stereographic north: a box around the pole reaches
	// latitude 90 at all longitudes.
	b, err = tr(3413, 4326).TransformBounds(Bounds{-1e6, -1e6, 1e6, 1e6}, 0)
	if assert.NoError(t, err) {
		assert.Equal(t, 90.0, b.MaxY)
		assert.Equal(t, -180.0, b.MinX)
		assert.Equal(t, 180.0, b.MaxX)
		assert.InDelta(t, 77.2, b.MinY, 0.5)
	}

	// Pacific Mercator (lon_0 150): a box across the antimeridian comes
	// back with MinX > MaxX.
	b, err = tr(3832, 4326).TransformBounds(Bounds{2e6, -1e6, 4e6, 1e6}, 0)
	if assert.NoError(t, err) {
		assert.True(t, b.MinX > b.MaxX, "%+v", b)
		assert.InDelta(t, 150+2e6/111319.49/1, b.MinX, 0.5)
	}

	// and a geographic box across the antimeridian goes the other way
	b, err = tr(4326, 3832).TransformBounds(Bounds{170, -5, -170, 5}, 0)
	if assert.NoError(t, err) {
		assert.True(t, b.MaxX > b.MinX)
		assert.InDelta(t, 20*111319.49, b.MaxX-b.MinX, 2000)
	}
}
