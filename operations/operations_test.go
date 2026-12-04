// Copyright (C) 2018, Michael P. Gerlek (Flaxen Consulting)
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package operations_test

import (
	"fmt"
	"testing"

	"github.com/go-spatial/proj/core"
	"github.com/go-spatial/proj/support"
	"github.com/stretchr/testify/assert"
)

type data struct {
	proj  string
	delta float64
	fwd   [][]float64
	inv   [][]float64
}

var testdata = []data{
	{
		// builtins.gie:21
		proj:  "+proj=aea   +ellps=GRS80  +lat_1=0 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 222571.608757106, 110653.326743030},
			{2, -1, 222706.306508391, -110484.267144400},
			{-2, 1, -222571.608757106, 110653.326743030},
			{-2, -1, -222706.306508391, -110484.267144400},
		},
		inv: [][]float64{
			{200, 100, 0.001796631, 0.000904369},
			{200, -100, 0.001796630, -0.000904370},
			{-200, 100, -0.001796631, 0.000904369},
			{-200, -100, -0.001796630, -0.000904370},
		},
	}, {
		// builtins.gie:2317
		proj:  "+proj=leac +ellps=GRS80 +lat_1=0 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2.0, 1.0, 220685.140542979, 112983.500889396},
		},
		inv: [][]float64{
			{200, 100, 0.001796645, 0.000904352},
		},
	}, {
		// builtins.gie:1247
		proj:  "+proj=etmerc +ellps=GRS80 +ellps=GRS80 +lat_1=0.5 +lat_2=2 +n=0.5 +zone=30",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 222650.796797586, 110642.229411933},
		},
		inv: [][]float64{
			{200, 100, 0.001796631, 0.000904369},
		},
	}, {
		// builtins.gie:4684
		proj:  "+proj=utm +ellps=GRS80  +lat_1=0.5 +lat_2=2 +n=0.5 +zone=30",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 1057002.405491298, 110955.141175949},
		},
		inv: [][]float64{
			{200, 100, -7.486952083, 0.000901940},
		},
	}, {
		// builtins.gie:2626
		proj:  "+proj=merc   +ellps=GRS80  +lat_1=0.5 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 222638.981586547, 110579.965218250},
		},
		inv: [][]float64{
			{200, 100, 0.001796631, 0.000904369},
		},
	}, {
		// ellipsoid.gie:141
		proj:  "proj=utm zone=32   ellps=GRS80 b=6000000",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{12, 55, 699293.0880, 5674591.5295},
		},
	}, {
		// builtins.gie:309
		proj:  "+proj=airy   +a=6400000    +lat_1=0 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 189109.886908621, 94583.752387504},
		},
	}, {
		// builtins.gie:428
		proj:  "+proj=august   +a=6400000    +lat_1=0 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 223404.978180972, 111722.340289763},
		},
	}, {
		// builtins.gie:1104
		proj:  "proj=eqc   +a=6400000    +lat_1=0.5 +lat_2=2",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, 223402.144255274, 111701.072127637},
			{2, -1, 223402.144255274, -111701.072127637},
			{-2, 1, -223402.144255274, 111701.072127637},
			{-2, -1, -223402.144255274, -111701.072127637},
		},
		inv: [][]float64{
			{200, 100, 0.001790493, 0.000895247},
			{200, -100, 0.001790493, -0.000895247},
			{-200, 100, -0.001790493, 0.000895247},
			{-200, -100, -0.001790493, -0.000895247},
		},
	},
	// The rows below were produced by PROJ 9.9 (proj -f %.6f) and
	// check the operations through the full LP to XY pipeline.
	{
		// EPSG:5514 without the datum shift
		proj:  "+proj=krovak +lat_0=49.5 +lon_0=24.8333333333333 +alpha=30.2881397527778 +k=0.9999 +x_0=0 +y_0=0 +ellps=bessel",
		delta: 0.001,
		fwd:   [][]float64{{15, 50, -703105.689937, -1058219.600826}},
		inv:   [][]float64{{-703105.689937, -1058219.600826, 15, 50}},
	}, {
		// builtins.gie:2087, forward only. The projection always uses
		// the Bessel ellipsoid. PROJ scales the inverse input by
		// 1/a of the ellipsoid named in the string (GRS80 here) rather
		// than Bessel's, so its inverse values for this case differ from
		// a true inverse by about 2 cm; the inverse values below were
		// produced by PROJ 9.9 with +ellps=bessel, which is the same
		// projection without that inconsistency.
		proj:  "+proj=krovak +ellps=GRS80",
		delta: 0.1 * 0.001,
		fwd: [][]float64{
			{2, 1, -3196535.232563641, -6617878.867551444},
			{-2, -1, -3831703.658501982, -6759107.170155395},
		},
		inv: [][]float64{
			{200, 100, 24.836219260, 59.758404029},
		},
	}, {
		// EPSG:5221 (Ferro meridian)
		proj:  "+proj=krovak +lat_0=49.5 +lon_0=42.5 +alpha=30.2881397527778 +k=0.9999 +x_0=0 +y_0=0 +ellps=bessel +pm=ferro",
		delta: 0.001,
		fwd:   [][]float64{{15, 50, -703105.689937, -1058219.600826}},
		inv:   [][]float64{{-703105.689937, -1058219.600826, 15, 50}},
	}, {
		proj:  "+proj=krovak +czech +lat_0=49.5 +lon_0=24.8333333333333 +alpha=30.2881397527778 +k=0.9999 +ellps=bessel",
		delta: 0.001,
		fwd:   [][]float64{{15, 50, 703105.689937, 1058219.600826}},
		inv:   [][]float64{{703105.689937, 1058219.600826, 15, 50}},
	}, {
		// EPSG:5516 without the datum shift
		proj:  "+proj=mod_krovak +lat_0=49.5 +lon_0=24.8333333333333 +alpha=30.2881397222222 +k=0.9999 +x_0=5000000 +y_0=5000000 +ellps=bessel",
		delta: 0.001,
		fwd:   [][]float64{{15, 50, -5703105.673710, -6058219.560836}},
		inv:   [][]float64{{-5703105.673710, -6058219.560836, 15, 50}},
	}, {
		proj:  "+proj=nzmg +lat_0=-41 +lon_0=173 +x_0=2510000 +y_0=6023150 +ellps=intl",
		delta: 0.001,
		fwd:   [][]float64{{174.5, -40.2, 2637714.546221, 6110879.363833}},
		inv:   [][]float64{{2637714.546221, 6110879.363833, 174.5, -40.2}},
	}, {
		// EPSG:6247 (Bogota urban grid)
		proj:  "+proj=col_urban +lat_0=4.68048611111111 +lon_0=-74.1465916666667 +x_0=92334.879 +y_0=109320.965 +h_0=2550 +ellps=GRS80",
		delta: 0.001,
		fwd:   [][]float64{{-74.1, 4.7, 97506.182011, 111479.883457}},
		inv:   [][]float64{{97506.182011, 111479.883457, -74.1, 4.7}},
	}, {
		proj:  "+proj=eqearth +ellps=WGS84",
		delta: 0.001,
		fwd:   [][]float64{{174.5, -40.2, 14809616.037816, -4943318.150569}},
		inv:   [][]float64{{14809616.037816, -4943318.150569, 174.5, -40.2}},
	}, {
		proj:  "+proj=eqearth +R=6371008.7714",
		delta: 0.001,
		fwd:   [][]float64{{174.5, -40.2, 14797858.512558, -4957410.040243}},
		inv:   [][]float64{{14797858.512558, -4957410.040243, 174.5, -40.2}},
	}, {
		// EPSG:32600 (UTM, northern hemisphere, zone in the easting)
		proj:  "+proj=tmerczoned +lat_0=0 +lon_0=-180 +width=6 +k_0=0.9996 +x_0=500000 +y_0=0 +ellps=WGS84",
		delta: 0.001,
		fwd: [][]float64{
			{174.5, -40.2, 60287213.244251, -4452953.084684},
			{-100.5, 40.2, 14372332.321149, 4451034.448287},
		},
		inv: [][]float64{
			{60287213.244251, -4452953.084684, 174.5, -40.2},
			{14372332.321149, 4451034.448287, -100.5, 40.2},
		},
	}, {
		// EPSG:8441 without the datum shift
		proj:  "+proj=labrd +lat_0=-18.9 +lon_0=46.4372291666667 +azi=18.9 +k=0.9995 +x_0=400000 +y_0=800000 +ellps=intl",
		delta: 0.001,
		fwd:   [][]float64{{47.5, -19.5, 511519.406938, 733271.043878}},
		inv:   [][]float64{{511519.406938, 733271.043878, 47.5, -19.5}},
	}, {
		// EPSG:10622 (local orthographic) in metres
		proj:  "+proj=ortho +lat_0=37.6289686531 +lon_0=-122.3939412704 +alpha=27.7928209333 +k=0.9999968 +x_0=0 +y_0=0 +ellps=GRS80",
		delta: 0.001,
		fwd:   [][]float64{{-122.4, 37.7, -4148.684082, 6725.155945}},
		inv:   [][]float64{{-4148.684082, 6725.155945, -122.4, 37.7}},
	}, {
		proj:  "+proj=ortho +lat_0=42.5333333333 +lon_0=-72.5333333334 +x_0=0 +y_0=0 +ellps=sphere",
		delta: 0.001,
		fwd:   [][]float64{{-70, 40, 215719.575924, -278377.432360}},
		inv:   [][]float64{{215719.575924, -278377.432360, -70, 40}},
	}, {
		// ESRI:102035 (+f=0 makes it spherical)
		proj:  "+proj=ortho +f=0 +lat_0=90 +lon_0=0 +ellps=WGS84",
		delta: 0.001,
		fwd:   [][]float64{{30, 60, 1594534.250000, -2761814.335409}},
		inv:   [][]float64{{1594534.250000, -2761814.335409, 30, 60}},
	}, {
		proj:  "+proj=ortho +lat_0=-90 +lon_0=0 +ellps=WGS84",
		delta: 0.001,
		fwd:   [][]float64{{30, -60, 1598552.293462, 2768773.790832}},
		inv:   [][]float64{{1598552.293462, 2768773.790832, 30, -60}},
	}, {
		proj:  "+proj=ortho +lat_0=0 +lon_0=0 +ellps=WGS84",
		delta: 0.001,
		fwd:   [][]float64{{30, 20, 2997918.191948, 2167696.787829}},
		inv:   [][]float64{{2997918.191948, 2167696.787829, 30, 20}},
	},
}

func TestConvert(t *testing.T) {
	assert := assert.New(t)

	for _, td := range testdata {

		ps, err := support.NewProjString(td.proj)
		assert.NoError(err)

		sys, opx, err := core.NewSystem(ps)
		assert.NoError(err)
		assert.NotNil(sys)
		assert.NotNil(opx)
		assert.EqualValues(sys, opx.GetSystem())

		op := opx.(core.IConvertLPToXY)

		for i, tc := range td.fwd {
			tag := fmt.Sprintf("%s (fwd/%d)", td.proj, i)
			input := &core.CoordLP{Lam: support.DDToR(tc[0]), Phi: support.DDToR(tc[1])}
			output, err := op.Forward(input)
			assert.NoError(err)

			x, y := output.X, output.Y
			assert.InDelta(tc[2], x, td.delta, tag)
			assert.InDelta(tc[3], y, td.delta, tag)
		}

		for i, tc := range td.inv {
			tag := fmt.Sprintf("%s (inv/%d)", td.proj, i)

			input := &core.CoordXY{X: tc[0], Y: tc[1]}
			output, err := op.Inverse(input)
			assert.NoError(err)

			l, p := output.Lam, output.Phi
			assert.InDelta(tc[2], support.RToDD(l), td.delta, tag)
			assert.InDelta(tc[3], support.RToDD(p), td.delta, tag)
		}
	}
}

func BenchmarkConvertEtMerc(b *testing.B) {

	ps, _ := support.NewProjString("+proj=utm +zone=32 +ellps=GRS80")
	_, opx, _ := core.NewSystem(ps)
	op := opx.(core.IConvertLPToXY)
	input := &core.CoordLP{Lam: support.DDToR(12.0), Phi: support.DDToR(55.0)}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, _ = op.Forward(input)
	}
}

func BenchmarkConvertAea(b *testing.B) {

	ps, _ := support.NewProjString("+proj=aea   +ellps=GRS80  +lat_1=0 +lat_2=2")
	_, opx, _ := core.NewSystem(ps)
	op := opx.(core.IConvertLPToXY)
	input := &core.CoordLP{Lam: support.DDToR(12.0), Phi: support.DDToR(55.0)}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, _ = op.Forward(input)
	}
}

func BenchmarkConvertAiry(b *testing.B) {

	ps, _ := support.NewProjString("+proj=airy   +a=6400000    +lat_1=0 +lat_2=2")
	_, opx, _ := core.NewSystem(ps)
	op := opx.(core.IConvertLPToXY)
	input := &core.CoordLP{Lam: support.DDToR(12.0), Phi: support.DDToR(55.0)}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, _ = op.Forward(input)
	}
}

func BenchmarkConvertEqc(b *testing.B) {
	ps, _ := support.NewProjString("+proj=eqc +a=6400000 +lat_1=0.5 +lat_2=2")
	_, opx, _ := core.NewSystem(ps)
	op := opx.(core.IConvertLPToXY)
	input := &core.CoordLP{Lam: support.DDToR(12.0), Phi: support.DDToR(55.0)}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, _ = op.Forward(input)
	}
}
