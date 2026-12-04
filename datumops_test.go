// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func mustParse(t testing.TB, s string) *CRS {
	t.Helper()
	c, err := Parse(s)
	if err != nil {
		t.Fatal(s, err)
	}
	return c
}

// The fast path (last operation first) must choose what the full
// selection chooses, for points everywhere, in any order.
func TestChooserFastPathAgrees(t *testing.T) {
	for _, p := range [][2]string{
		{"EPSG:4230", "EPSG:4326"}, {"EPSG:4267", "EPSG:4326"}, {"EPSG:4269", "EPSG:4326"},
		{"EPSG:4152", "EPSG:4269"}, {"EPSG:4326", "EPSG:23031"}, {"EPSG:4618", "EPSG:4326"},
		{"EPSG:4284", "EPSG:4326"}, {"EPSG:4230", "EPSG:4314"},
	} {
		tr, err := NewTransformer(mustParse(t, p[0]), mustParse(t, p[1]))
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.ch.ops) < 2 {
			t.Errorf("%s -> %s: %d prepared operations", p[0], p[1], len(tr.ch.ops))
			continue
		}
		r := rand.New(rand.NewSource(1))
		var last int32 = -1
		for i := 0; i < 20000; i++ {
			var x, y float64
			if tr.src.geog {
				x, y = r.Float64()*400-200, r.Float64()*180-90
			} else {
				x, y = r.Float64()*2e6-5e5, r.Float64()*1e7
			}
			if i%3 != 0 {
				// runs of nearby points, as real data comes
				x, y = x*0.01+10, y*0.01+50
			}
			want := tr.ch.full(x, y)
			if got := tr.ch.pick(x, y, &last); got != want {
				t.Fatalf("%s -> %s at %v %v: fast path %d, full %d", p[0], p[1], x, y, got, want)
			}
		}
	}
}

func TestOperationAt(t *testing.T) {
	tests := []struct {
		src, dst string
		x, y     float64
		name     string
	}{
		// NAD83 in California: the null transformation; in Hawaii (3)
		{"EPSG:4269", "EPSG:4326", -122.49, 37.88, "NAD83 to WGS 84 (1)"},
		{"EPSG:4269", "EPSG:4326", -157.86, 21.31, "NAD83 to WGS 84 (3)"},
		// HARN in the conterminous states and on Guam
		{"EPSG:4152", "EPSG:4326", -100, 40, "NAD83(HARN) to WGS 84 (3)"},
		{"EPSG:4152", "EPSG:4326", 144.8, 13.4, "NAD83(HARN) to WGS 84 (1)"},
		// ED50 in Spain, Denmark and the North Sea
		{"EPSG:4230", "EPSG:4326", -3.7, 40.4, "ED50 to WGS 84 (28)"},
		{"EPSG:4230", "EPSG:4326", 9.5, 56, "ED50 to WGS 84 (25)"},
		// projected source: the area is tested in the CRS's coordinates
		{"EPSG:23030", "EPSG:4326", 440000, 4472000, "ED50 to WGS 84 (28)"},
		// the inverse direction
		{"EPSG:4326", "EPSG:4230", 9.5, 56, "Inverse of ED50 to WGS 84 (25)"},
		// NAD83 to NAD83(2011) without grids: PROJ's ballpark offset
		{"EPSG:4269", "EPSG:6318", -100, 40, "Ballpark geographic offset from NAD83 to NAD83(2011)"},
	}
	for _, tt := range tests {
		tr, err := NewTransformer(mustParse(t, tt.src), mustParse(t, tt.dst))
		if !assert.NoError(t, err) {
			continue
		}
		op, ok := tr.OperationAt(tt.x, tt.y)
		assert.True(t, ok, tt.src)
		assert.Equal(t, tt.name, op.Name, "%s -> %s at %v %v", tt.src, tt.dst, tt.x, tt.y)
	}
	// same datum: no operation
	tr, _ := NewTransformer(mustParse(t, "EPSG:4269"), mustParse(t, "EPSG:2227"))
	_, ok := tr.OperationAt(-122, 37)
	assert.False(t, ok)
}

func TestAccuracyOperations(t *testing.T) {
	tr, _ := NewTransformer(mustParse(t, "EPSG:4230"), mustParse(t, "EPSG:4326"))
	a := tr.Accuracy()
	assert.True(t, a.DatumShift)
	assert.Greater(t, len(a.Operations), 20)
	assert.Equal(t, "EPSG:1133", a.Operations[0].Code)
	assert.True(t, a.Operations[len(a.Operations)-1].Ballpark)
	assert.Equal(t, 44.0, a.Metres) // the worst ED50 Helmert (Greece, Tunisia...)

	tr, _ = NewTransformer(mustParse(t, "EPSG:28992"), mustParse(t, "EPSG:4326"))
	a = tr.Accuracy()
	assert.Equal(t, 1, len(a.Operations))
	assert.Equal(t, 1.5, a.Metres)
	assert.False(t, a.Approximate)
}

// An explicit +towgs84 is the only operation for its side.
func TestExplicitTowgs84Wins(t *testing.T) {
	src, err := FromProjString("+proj=longlat +ellps=intl +towgs84=-87,-98,-121 +no_defs")
	if err != nil {
		t.Fatal(err)
	}
	dst := mustParse(t, "EPSG:4326")
	tr, _ := NewTransformer(src, dst)
	assert.Equal(t, 1, len(tr.Accuracy().Operations))
	// ED50 to WGS 84 (1) has these terms: same result as PROJ there,
	// while EPSG:4230 itself uses (28) in Spain
	x, y, _ := tr.TransformPoint(-3.7, 40.4)
	tr2, _ := NewTransformer(mustParse(t, "EPSG:4230"), dst)
	x2, y2, _ := tr2.TransformPoint(-3.7, 40.4)
	assert.Greater(t, (x-x2)*(x-x2)+(y-y2)*(y-y2), 1e-11)

	// explicit on one side, candidates on the other
	tr3, _ := NewTransformer(src, mustParse(t, "EPSG:4269"))
	assert.Equal(t, 4, len(tr3.Accuracy().Operations))
}

// A WKT datum without TOWGS84 that the registry knows gets the datum's
// candidates.
func TestWKTDatumCandidates(t *testing.T) {
	wkt := `GEOGCS["ED50",DATUM["European_Datum_1950",SPHEROID["International 1924",6378388,297]],PRIMEM["Greenwich",0],UNIT["degree",0.0174532925199433]]`
	c, err := FromWKT(wkt)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := NewTransformer(c, mustParse(t, "EPSG:4326"))
	op, ok := tr.OperationAt(-3.7, 40.4)
	assert.True(t, ok)
	assert.Equal(t, "ED50 to WGS 84 (28)", op.Name)

	withTerms := strings.Replace(wkt, `297]]`, `297],TOWGS84[-87,-98,-121,0,0,0,0]]`, 1)
	c2, err := FromWKT(withTerms)
	if err != nil {
		t.Fatal(err)
	}
	tr2, _ := NewTransformer(c2, mustParse(t, "EPSG:4326"))
	assert.Equal(t, 1, len(tr2.Accuracy().Operations))
}

func TestTransformMultiNoAllocs(t *testing.T) {
	tr, _ := NewTransformer(mustParse(t, "EPSG:4326"), mustParse(t, "EPSG:23030"))
	xy := make([]float64, 200)
	allocs := testing.AllocsPerRun(10, func() {
		for i := 0; i < len(xy); i += 2 {
			xy[i], xy[i+1] = -3.7+float64(i)*0.01, 40.4
		}
		_ = tr.Transform(xy)
	})
	assert.Equal(t, 0.0, allocs)
}
