// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package core_test

import (
	"testing"

	"github.com/go-spatial/proj/core"
	"github.com/go-spatial/proj/support"
	"github.com/stretchr/testify/assert"

	// need to pull in the operations table entries
	_ "github.com/go-spatial/proj/operations"
)

// Expected values are from PROJ 9.9 (proj and cs2cs) for the point
// 104.5W 40.25N.
func TestSystemParameters(t *testing.T) {
	tests := []struct {
		proj string
		x, y float64
	}{
		{"+proj=utm +zone=13 +ellps=GRS80", 542523.885870, 4455625.260950},
		{"+proj=utm +zone=13", 542523.885870, 4455625.260950}, // GRS80 is the default
		{"+proj=utm +zone=13 +ellps=GRS80 +units=us-ft", 1779930.448891, 14618163.876968},
		{"+proj=utm +zone=13 +ellps=GRS80 +units=us-in", 21359165.386688, 175417966.523615},
		{"+proj=utm +zone=13 +ellps=GRS80 +to_meter=0.3047972654", 1779949.978087, 14618324.265813},
		{"+proj=etmerc +axis=wsu +lon_0=-105 +ellps=GRS80", -42540.902231, -4457408.224240},
		{"+proj=etmerc +axis=swu +lon_0=-105 +ellps=GRS80", -4457408.224240, -42540.902231},
		{"+proj=etmerc +axis=neu +lon_0=-105 +ellps=GRS80", 4457408.224240, 42540.902231},
		{"+proj=merc +ellps=clrk80ign +pm=paris", -11893275.163608, 4874359.906823},
		{"+proj=merc +ellps=APL4.9", -11632886.787897, 4874723.980208},
	}

	for _, tc := range tests {
		t.Run(tc.proj, func(t *testing.T) {
			ps, err := support.NewProjString(tc.proj)
			assert.NoError(t, err)
			_, opx, err := core.NewSystem(ps)
			if !assert.NoError(t, err) {
				return
			}
			op := opx.(*core.ConvertLPToXY)

			lp := core.CoordLP{Lam: support.DDToR(-104.5), Phi: support.DDToR(40.25)}
			xy, err := op.Fwd(lp)
			assert.NoError(t, err)
			assert.InDelta(t, tc.x, xy.X, 1e-5)
			assert.InDelta(t, tc.y, xy.Y, 1e-5)

			back, err := op.Inv(xy)
			assert.NoError(t, err)
			assert.InDelta(t, lp.Lam, back.Lam, 1e-12)
			assert.InDelta(t, lp.Phi, back.Phi, 1e-12)
		})
	}
}

func TestDatumByID(t *testing.T) {
	for _, id := range []string{"WGS84", "NAD83", "NAD27", "OSGB36", "potsdam"} {
		ps, err := support.NewProjString("+proj=merc +datum=" + id)
		assert.NoError(t, err)
		sys, _, err := core.NewSystem(ps)
		assert.NoError(t, err, id)
		assert.NotNil(t, sys, id)
	}
}

func TestForwardDoesNotModifyInput(t *testing.T) {
	ps, err := support.NewProjString("+proj=utm +zone=13 +ellps=GRS80")
	assert.NoError(t, err)
	_, opx, err := core.NewSystem(ps)
	assert.NoError(t, err)
	op := opx.(core.IConvertLPToXY)

	lp := &core.CoordLP{Lam: support.DDToR(-104.5), Phi: support.DDToR(40.25)}
	before := *lp
	_, err = op.Forward(lp)
	assert.NoError(t, err)
	assert.Equal(t, before, *lp)
}
