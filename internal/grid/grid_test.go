// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package grid

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const deg = math.Pi / 180

// gridDir is the proj-data directory (PROJ_GRID_TEST_DIR overrides it).
func gridDir() string {
	if d := os.Getenv("PROJ_GRID_TEST_DIR"); d != "" {
		return d
	}
	return "/opt/homebrew/share/proj"
}

// gridFile reads a grid file from testdata or proj-data; nil when absent.
func gridFile(name string) []byte {
	for _, d := range []string{"../../testdata", gridDir()} {
		if b, err := os.ReadFile(filepath.Join(d, name)); err == nil {
			return b
		}
	}
	return nil
}

func readGrid(t *testing.T, name string) []byte {
	t.Helper()
	b := gridFile(name)
	if b == nil {
		t.Skipf("%s not found", name)
	}
	return b
}

// The expected values are PROJ's cct with +proj=hgridshift or
// +proj=gridshift on the same file, forward and inverse; "-" marks a
// point the grid does not cover.
var hgridCases = []struct {
	file     string
	lon, lat float64
	fwd, inv [2]float64
}{
	{"us_noaa_cnhpgn.tif", -122.495, 37.879, [2]float64{-122.495000667455, 37.879001546531}, [2]float64{-122.494999332537, 37.878998453478}},
	{"us_noaa_cnhpgn.tif", -75.7, 45.4, [2]float64{}, [2]float64{}},
	{"ca_nrc_ntv2_0.tif", -75.7, 45.4, [2]float64{-75.699672358345, 45.400051297224}, [2]float64{-75.700327625029, 45.399948701644}},
	{"ca_nrc_ntv2_0.tif", -123.1, 49.25, [2]float64{-123.101319722177, 49.249829091663}, [2]float64{-123.098680297959, 49.250170882310}},
	{"us_noaa_conus.tif", -122.495, 37.879, [2]float64{-122.496084406149, 37.878926515731}, [2]float64{-122.493915612769, 37.879073490525}},
	{"us_noaa_conus.tif", -75.7, 45.4, [2]float64{-75.699703467718, 45.400039535378}, [2]float64{-75.700296520255, 45.399960464569}},
	{"us_noaa_conus.tif", -1.5, 52.5, [2]float64{}, [2]float64{}},
	{"uk_os_OSTN15_NTv2_OSGBtoETRS.tif", -1.5, 52.5, [2]float64{-1.501480157001, 52.500390718874}, [2]float64{-1.498519695038, 52.499609201549}},
	{"us_noaa_alaska.tif", -150, 61.2, [2]float64{-150.002217812157, 61.199449671421}, [2]float64{-149.997782358111, 61.200550336485}},
}

func TestHGridShift(t *testing.T) {
	sets := map[string]*Set{}
	n := 0
	for _, c := range hgridCases {
		s := sets[c.file]
		if s == nil {
			data := gridFile(c.file)
			if data == nil {
				continue
			}
			var err error
			if s, err = Open(c.file, data); err != nil {
				t.Fatalf("%s: %v", c.file, err)
			}
			sets[c.file] = s
		}
		for k, want := range [][2]float64{c.fwd, c.inv} {
			x, y, ok := Apply([]*Set{s}, c.lon*deg, c.lat*deg, k == 1)
			if want == ([2]float64{}) {
				if ok {
					t.Errorf("%s %v %v (inverse %v): %v %v, want outside", c.file, c.lon, c.lat, k == 1, x/deg, y/deg)
				}
				continue
			}
			if !ok || math.Abs(x/deg-want[0]) > 1e-11 || math.Abs(y/deg-want[1]) > 1e-11 {
				t.Errorf("%s %v %v (inverse %v): %.12f %.12f %v, cct %.12f %.12f", c.file, c.lon, c.lat, k == 1, x/deg, y/deg, ok, want[0], want[1])
			}
		}
		n++
	}
	t.Logf("%d of %d cases (the others need proj-data)", n, len(hgridCases))
}

func TestGridShiftNADCON5(t *testing.T) {
	const f = "us_noaa_nadcon5_nad83_1986_nad83_harn_conus.tif"
	s, err := OpenGeneric(f, readGrid(t, f))
	if err != nil {
		t.Fatal(err)
	}
	q, err := NewGridShift([]*GSet{s}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		lon, lat float64
		fwd, inv [2]float64
	}{
		{-122.495, 37.879, [2]float64{-122.495001019329, 37.879001355376}, [2]float64{-122.494998980671, 37.878998644624}},
		{-75.7, 40.4, [2]float64{-75.699998966859, 40.400001616545}, [2]float64{-75.700001033141, 40.399998383455}},
		{-100, 35, [2]float64{-100.000002091811, 34.999998771842}, [2]float64{-99.999997908189, 35.000001228158}},
	} {
		for k, want := range [][2]float64{c.fwd, c.inv} {
			x, y, _, ok := q.Apply(c.lon*deg, c.lat*deg, 0, k == 1)
			if !ok || math.Abs(x/deg-want[0]) > 1e-11 || math.Abs(y/deg-want[1]) > 1e-11 {
				t.Errorf("%v %v (inverse %v): %.12f %.12f %v, cct %.12f %.12f", c.lon, c.lat, k == 1, x/deg, y/deg, ok, want[0], want[1])
			}
		}
	}
}

// TestOpenAll opens every GeoTIFF grid of proj-data: the horizontal and
// generic grids must load; others (vertical, deformation) are only
// parsed.
func TestOpenAll(t *testing.T) {
	if testing.Short() {
		t.Skip("reads every grid file")
	}
	files, _ := filepath.Glob(filepath.Join(gridDir(), "*.tif"))
	if len(files) == 0 {
		t.Skipf("no grids in %s", gridDir())
	}
	n := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(f)
		tf, err := parseTIFF(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		typ := ""
		for _, d := range tf.ifds {
			im, err := tf.image(d)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				break
			}
			if v := parseMetadata(d.strings[tagGDALMetadata], im.samples).item(-1, "TYPE"); v != "" {
				typ = v
			}
		}
		_, gerr := OpenGeneric(name, data)
		if gerr != nil && !strings.Contains(gerr.Error(), "projected") {
			t.Errorf("%s (generic): %v", name, gerr)
		}
		if typ == "HORIZONTAL_OFFSET" {
			// hgridshift needs longitude and latitude offsets; the one
			// grid of projected easting and northing offsets
			// (cz_cuzk_table_-y-x_3_v1710.tif) is only a generic grid
			if _, err := Open(name, data); err != nil && gerr != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		n++
	}
	t.Logf("%d grid files read", n)
}
