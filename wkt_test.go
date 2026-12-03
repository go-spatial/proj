// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package proj

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// WKT from PROJ 9.9 projinfo.
func TestFromWKT(t *testing.T) {
	tests := []struct {
		name    string
		wkt     string
		ref     string     // registry CRS it must agree with
		pt      [2]float64 // WGS 84 lon, lat
		towgs84 string     // expected +towgs84 term, "" for none
		id      string     // expected ID when taken from the registry
	}{
		{
			name: "Esri Web Mercator",
			wkt:  `PROJCS["WGS_1984_Web_Mercator_Auxiliary_Sphere",GEOGCS["GCS_WGS_1984",DATUM["D_WGS_1984",SPHEROID["WGS_1984",6378137.0,298.257223563]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Mercator_Auxiliary_Sphere"],PARAMETER["False_Easting",0.0],PARAMETER["False_Northing",0.0],PARAMETER["Central_Meridian",0.0],PARAMETER["Standard_Parallel_1",0.0],PARAMETER["Auxiliary_Sphere_Type",0.0],UNIT["Meter",1.0]]`,
			ref:  "EPSG:3857", pt: [2]float64{-0.1278, 51.5074},
		},
		{
			name: "Esri NTF Paris in grads",
			wkt:  `PROJCS["NTF_Paris_Lambert_Zone_II",GEOGCS["GCS_NTF_Paris",DATUM["Nouvelle_Triangulation_Francaise_(Paris)",SPHEROID["Clarke_1880_IGN",6378249.2,293.466021293627]],PRIMEM["Paris",2.33722917],UNIT["Grad",0.0157079632679489]],PROJECTION["Lambert_Conformal_Conic"],PARAMETER["False_Easting",600000.0],PARAMETER["False_Northing",2200000.0],PARAMETER["Central_Meridian",0.0],PARAMETER["Standard_Parallel_1",52.0],PARAMETER["Scale_Factor",0.99987742],PARAMETER["Latitude_Of_Origin",52.0],UNIT["Meter",1.0]]`,
			ref:  "EPSG:27572", pt: [2]float64{2.35, 48.85}, towgs84: "-168,-60,320",
		},
		{
			name: "Esri Krovak east north",
			wkt:  `PROJCS["S-JTSK_Krovak_East_North",GEOGCS["GCS_S_JTSK",DATUM["D_S_JTSK",SPHEROID["Bessel_1841",6377397.155,299.1528128]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Krovak"],PARAMETER["False_Easting",0.0],PARAMETER["False_Northing",0.0],PARAMETER["Pseudo_Standard_Parallel_1",78.5],PARAMETER["Scale_Factor",0.9999],PARAMETER["Azimuth",30.28813975277778],PARAMETER["Longitude_Of_Center",24.83333333333333],PARAMETER["Latitude_Of_Center",49.5],PARAMETER["X_Scale",-1.0],PARAMETER["Y_Scale",1.0],PARAMETER["XY_Plane_Rotation",90.0],UNIT["Meter",1.0]]`,
			ref:  "EPSG:5514", pt: [2]float64{15, 50}, towgs84: "589,76,480",
		},
		{
			name: "Esri Krovak south west",
			wkt:  `PROJCS["S-JTSK_Krovak",GEOGCS["GCS_S_JTSK",DATUM["D_S_JTSK",SPHEROID["Bessel_1841",6377397.155,299.1528128]],PRIMEM["Greenwich",0.0],UNIT["Degree",0.0174532925199433]],PROJECTION["Krovak"],PARAMETER["False_Easting",0.0],PARAMETER["False_Northing",0.0],PARAMETER["Pseudo_Standard_Parallel_1",78.5],PARAMETER["Scale_Factor",0.9999],PARAMETER["Azimuth",30.28813975277778],PARAMETER["Longitude_Of_Center",24.83333333333333],PARAMETER["Latitude_Of_Center",49.5],PARAMETER["X_Scale",1.0],PARAMETER["Y_Scale",1.0],PARAMETER["XY_Plane_Rotation",0.0],UNIT["Meter",1.0]]`,
			ref:  "EPSG:5513", pt: [2]float64{15, 50}, towgs84: "589,76,480",
		},
		{
			name: "OGC with authority",
			wkt:  `PROJCS["NTF (Paris) / Lambert zone II",GEOGCS["NTF (Paris)",DATUM["Nouvelle_Triangulation_Francaise_Paris",SPHEROID["Clarke 1880 (IGN)",6378249.2,293.466021293627,AUTHORITY["EPSG","7011"]],AUTHORITY["EPSG","6807"]],PRIMEM["Paris",2.33722917,AUTHORITY["EPSG","8903"]],UNIT["grad",0.0157079632679489,AUTHORITY["EPSG","9105"]],AUTHORITY["EPSG","4807"]],PROJECTION["Lambert_Conformal_Conic_1SP"],PARAMETER["latitude_of_origin",52],PARAMETER["central_meridian",0],PARAMETER["scale_factor",0.99987742],PARAMETER["false_easting",600000],PARAMETER["false_northing",2200000],UNIT["metre",1,AUTHORITY["EPSG","9001"]],AXIS["Easting",EAST],AXIS["Northing",NORTH],AUTHORITY["EPSG","27572"]]`,
			ref:  "EPSG:27572", pt: [2]float64{2.35, 48.85}, towgs84: "-168,-60,320", id: "EPSG:27572",
		},
		{
			name: "OGC geographic with TOWGS84, compound",
			wkt:  `COMPD_CS["OSGB36 + ODN",GEOGCS["OSGB 1936",DATUM["OSGB_1936",SPHEROID["Airy 1830",6377563.396,299.3249646],TOWGS84[446.448,-125.157,542.06,0.15,0.247,0.842,-20.489]],PRIMEM["Greenwich",0],UNIT["degree",0.0174532925199433]],VERT_CS["ODN height",VERT_DATUM["Ordnance Datum Newlyn",2005],UNIT["metre",1]]]`,
			ref:  "EPSG:4277", pt: [2]float64{-1.5, 52.5}, towgs84: "446.448,-125.157,542.06,0.15,0.247,0.842,-20.489",
		},
	}
	wgs84, _ := FromEPSG(4326)
	for _, tt := range tests {
		c, err := FromWKT(tt.wkt)
		if !assert.NoError(t, err, tt.name) {
			continue
		}
		assert.Equal(t, tt.id, c.ID(), tt.name)
		assert.Equal(t, tt.towgs84, projTerm(c.ProjString(), "towgs84"), tt.name)
		ref, err := Parse(tt.ref)
		if !assert.NoError(t, err) {
			continue
		}
		t1, _ := NewTransformer(wgs84, ref)
		t2, _ := NewTransformer(wgs84, c)
		x1, y1, err1 := t1.TransformPoint(tt.pt[0], tt.pt[1])
		x2, y2, err2 := t2.TransformPoint(tt.pt[0], tt.pt[1])
		assert.NoError(t, err1, tt.name)
		assert.NoError(t, err2, tt.name)
		assert.InDelta(t, x1, x2, 1e-6, tt.name)
		assert.InDelta(t, y1, y2, 1e-6, tt.name)

		// Parse recognises WKT too
		c2, err := Parse("  " + tt.wkt)
		if assert.NoError(t, err, tt.name) {
			assert.Equal(t, c.ProjString(), c2.ProjString())
		}
	}
}

func TestFromWKTErrors(t *testing.T) {
	for _, s := range []string{
		`PROJCS["x",GEOGCS["y"`,
		`PROJCS["x",GEOGCS["y",DATUM["d",SPHEROID["s",6378137,298.257223563]],PRIMEM["Greenwich",0],UNIT["degree",0.0174532925199433]],PROJECTION["No_Such_Method"],UNIT["metre",1]]`,
		`GEOCCS["WGS 84",DATUM["WGS_1984",SPHEROID["WGS 84",6378137,298.257223563]],PRIMEM["Greenwich",0],UNIT["metre",1]]`,
	} {
		_, err := FromWKT(s)
		assert.Error(t, err, s)
	}
	_, err := FromWKT(`PROJCS["x",GEOGCS["y",DATUM["d",SPHEROID["s",6378137,298.257223563]],PRIMEM["Greenwich",0],UNIT["degree",0.0174532925199433]],PROJECTION["No_Such_Method"],UNIT["metre",1]]`)
	assert.True(t, strings.Contains(err.Error(), "No_Such_Method"))
}
