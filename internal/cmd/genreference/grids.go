// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package main

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/go-spatial/proj/internal/registry"
)

// gridCases are the datum families checked with grids installed.
var gridCases = []struct {
	group, src, dst string
	area            string // CRS whose area of use the points cover ("" = src)
	nx, ny          int
	projected       bool // dst is projected: points are longitudes and latitudes in src (EPSG:4326)
}{
	{"NAD83/WGS84", "EPSG:4269", "EPSG:4326", "", 16, 10, false},
	{"NAD27/NAD83", "EPSG:4267", "EPSG:4269", "", 16, 10, false},
	{"NAD27/NAD83", "EPSG:4267", "EPSG:4326", "", 16, 10, false},
	{"Old Hawaiian/NAD83", "EPSG:4135", "EPSG:4269", "", 6, 6, false},
	{"NAD83/HARN", "EPSG:4269", "EPSG:4152", "", 16, 10, false},
	{"NAD83/HARN", "EPSG:4152", "EPSG:4269", "", 16, 10, false},
	{"HARN/NSRS2007", "EPSG:4152", "EPSG:4759", "", 16, 10, false},
	{"HARN/NSRS2011", "EPSG:4152", "EPSG:6318", "", 16, 10, false},
	{"NSRS2007/NSRS2011", "EPSG:4759", "EPSG:6318", "", 16, 10, false},
	{"NAD83(2011)/WGS84", "EPSG:6318", "EPSG:4326", "", 16, 10, false},
	{"NTv2 Canada", "EPSG:4267", "EPSG:4617", "EPSG:4617", 16, 10, false},
	{"NTv2 Canada", "EPSG:4269", "EPSG:4617", "EPSG:4617", 16, 10, false},
	{"NTv2 Canada", "EPSG:4617", "EPSG:4326", "", 16, 10, false},
	{"OSGB36", "EPSG:4277", "EPSG:4326", "", 10, 12, false},
	{"OSGB36", "EPSG:4277", "EPSG:4258", "", 10, 12, false},
	{"OSGB36", "EPSG:4326", "EPSG:27700", "EPSG:27700", 8, 10, true},
	{"NAD83 UTM", "EPSG:4326", "EPSG:26910", "EPSG:26910", 8, 8, true},
	{"NAD83 state plane", "EPSG:4326", "EPSG:2227", "EPSG:2227", 8, 8, true},
	{"NAD27 state plane", "EPSG:4326", "EPSG:32040", "EPSG:32040", 8, 8, true},
	{"ED50", "EPSG:4230", "EPSG:4326", "", 14, 10, false},
	{"DHDN", "EPSG:4314", "EPSG:4258", "", 10, 10, false},
	{"GDA94", "EPSG:4283", "EPSG:7844", "", 12, 10, false},
	{"NZGD49", "EPSG:4272", "EPSG:4167", "", 8, 10, false},
	{"Tokyo", "EPSG:4301", "EPSG:4612", "", 10, 10, false},
}

// gridReference writes gridref.tsv.gz: the T lines of cs2cs run with the
// grid files of dir installed, for the families in gridCases and, for
// every grid-based operation to WGS 84 in the registry, three points of
// its area of use (group "grid:" and the grid files).
func (g *gen) gridReference(dir, outDir string, workers int) {
	os.Setenv("PROJ_DATA", dir)
	os.Setenv("PROJ_LIB", dir)
	ax := &axisCache{projinfo: g.projinfo, m: map[string]bool{}}
	var cases []*datumCase
	for _, c := range gridCases {
		if !usable(c.src) || !usable(c.dst) {
			continue
		}
		area := c.area
		if area == "" {
			area = c.src
		}
		dc := &datumCase{group: c.group, src: c.src, dst: c.dst, toGeog: c.projected}
		if c.projected {
			dc.pts = grid(entryOf(area), c.nx, c.ny)
		} else {
			dc.pts = overlap(entryOf(area), entryOf(c.dst), c.nx, c.ny)
		}
		cases = append(cases, dc)
	}
	// every grid-based operation to WGS 84, at three points of its area,
	// from the first geographic CRS whose list holds it
	seen := map[string]bool{}
	files := map[string]bool{}
	for _, e := range registry.All() {
		if e.Proj == "" || e.Deprecated || e.Kind != registry.Geographic || !usable(e.ID()) {
			continue
		}
		l, ok := e.ToWGS84Grids()
		if !ok || l == nil {
			continue
		}
		pts := map[string][][2]float64{}
		var keys []string
		for _, o := range l.Ops {
			if len(o.Grids) == 0 || !o.HasArea {
				continue
			}
			key := strings.Join(o.Grids, "+")
			if seen[key] {
				continue
			}
			seen[key] = true
			for _, f := range o.Grids {
				files[f] = true
			}
			keys = append(keys, key)
			pts[key] = points(&registry.Entry{HasArea: true, West: o.West, South: o.South, East: o.East, North: o.North})
		}
		for _, k := range keys {
			cases = append(cases, &datumCase{group: "grid:" + k, src: e.ID(), dst: "EPSG:4326", pts: pts[k]})
		}
	}
	// every grid-based operation between two other datums, from the first
	// geographic CRS of each datum
	byDatum := map[string]*registry.Entry{}
	for _, e := range registry.All() {
		if e.Proj == "" || e.Deprecated || e.Kind != registry.Geographic || e.DatumKey == "" || !usable(e.ID()) {
			continue
		}
		if byDatum[e.DatumKey] == nil {
			byDatum[e.DatumKey] = e
		}
	}
	for _, p := range registry.GridPairs() {
		a, b, _ := strings.Cut(p, " ")
		ea, eb := byDatum[a], byDatum[b]
		if ea == nil || eb == nil {
			continue
		}
		l, rev, ok := registry.DatumPairGrids(a, b)
		if !ok || l == nil {
			continue
		}
		src, dst := ea, eb
		if rev {
			src, dst = eb, ea
		}
		for _, o := range l.Ops {
			if len(o.Grids) == 0 || !o.HasArea {
				continue
			}
			key := strings.Join(o.Grids, "+")
			if seen[key] {
				continue
			}
			seen[key] = true
			for _, f := range o.Grids {
				files[f] = true
			}
			pts := points(&registry.Entry{HasArea: true, West: o.West, South: o.South, East: o.East, North: o.North})
			cases = append(cases, &datumCase{group: "grid:" + key, src: src.ID(), dst: dst.ID(), pts: pts})
		}
	}
	log.Printf("%d grid cases, %d grid files in the sweep", len(cases), len(files))

	var wg sync.WaitGroup
	ch := make(chan *datumCase)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range ch {
				g.runDatum(ax, c)
			}
		}()
	}
	for _, c := range cases {
		ch <- c
	}
	close(ch)
	wg.Wait()

	meta := registry.Metadata()
	var out bytes.Buffer
	fmt.Fprintf(&out, "# generated by internal/cmd/genreference -grids with PROJ %s (EPSG %s) and the grids of proj-data. Do not edit.\n",
		meta["PROJ.VERSION"], meta["EPSG.VERSION"])
	n := 0
	for _, c := range cases {
		for _, l := range c.lines {
			out.WriteString(l + "\n")
			n++
		}
	}
	// grid files of the directory no operation in the sweep reads
	ents, _ := os.ReadDir(dir)
	var unused []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tif") && !files[e.Name()] {
			unused = append(unused, e.Name())
		}
	}
	sort.Strings(unused)
	log.Printf("%d points; %d .tif files in %s not read by a grid operation to WGS 84: %s", n, len(unused), dir, strings.Join(unused, " "))
	if err := writeGz(filepath.Join(outDir, "gridref.tsv.gz"), out.Bytes()); err != nil {
		log.Fatal(err)
	}
}
