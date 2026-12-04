// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package registry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoad(t *testing.T) {
	if !assert.NoError(t, Err()) {
		return
	}
	assert.Greater(t, len(All()), 9000)
	m := Metadata()
	assert.NotEmpty(t, m["EPSG.VERSION"])
	assert.NotEmpty(t, m["PROJ.VERSION"])
}

func TestLookup(t *testing.T) {
	tests := []struct {
		auth, code string
		kind       Kind
		name       string
		proj       string // substring
	}{
		{"EPSG", "4326", Geographic, "WGS 84", "+proj=longlat +ellps=WGS84 +towgs84=0,0,0"},
		{"epsg", "3857", Projected, "WGS 84 / Pseudo-Mercator", "+nadgrids=@null"},
		{"EPSG", "2229", Projected, "NAD83 / California zone 5 (ftUS)", "+units=us-ft"},
		{"EPSG", "27700", Projected, "OSGB36 / British National Grid", "+towgs84=446.448,-125.157,542.06"},
		{"ESRI", "102100", Projected, "WGS_1984_Web_Mercator_Auxiliary_Sphere", "+proj=merc"},
		{"EPSG", "32633", Projected, "WGS 84 / UTM zone 33N", "+proj=utm +zone=33"},
	}
	for _, tt := range tests {
		e, ok := Lookup(tt.auth, tt.code)
		if !assert.True(t, ok, tt.code) {
			continue
		}
		assert.Equal(t, tt.kind, e.Kind, tt.code)
		assert.Equal(t, tt.name, e.Name, tt.code)
		assert.True(t, strings.Contains(e.Proj, tt.proj), "%s: %s", tt.code, e.Proj)
	}
	_, ok := Lookup("EPSG", "1")
	assert.False(t, ok)
}

func TestByName(t *testing.T) {
	l := ByName("NAD_1983_StatePlane_California_V_FIPS_0405_Feet")
	if !assert.NotEmpty(t, l) {
		return
	}
	assert.Equal(t, "EPSG:2229", l[0].ID())

	l = ByName("GCS_WGS_1984")
	if !assert.NotEmpty(t, l) {
		return
	}
	assert.Equal(t, "EPSG:4326", l[0].ID())

	l = ByDatum("D_North_American_1983")
	if !assert.NotEmpty(t, l) {
		return
	}
	assert.Equal(t, "EPSG", l[0].Auth)
	assert.Contains(t, l[0].Proj, "+towgs84=0,0,0")
}

func TestNormalizeName(t *testing.T) {
	assert.Equal(t, "nad83_california_zone_5_ftus", NormalizeName("NAD83 / California zone 5 (ftUS)"))
	assert.Equal(t, "wgs_1984", NormalizeName("GCS_WGS_1984"))
	assert.Equal(t, "north_american_1983", NormalizeName("D_North_American_1983"))
}
