// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/go-spatial/proj/internal/registry"
)

// projEnv is the environment of every PROJ command: no network.
func projEnv() []string { return append(os.Environ(), "PROJ_NETWORK=OFF") }

// checkNoGrids refuses to run when PROJ can see grid files: the datum
// reference must be what PROJ does without grids.
func checkNoGrids(projinfo string) error {
	cmd := exec.Command(projinfo, "--searchpaths")
	cmd.Env = projEnv()
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("projinfo --searchpaths: %v", err)
	}
	for _, dir := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		ents, err := os.ReadDir(strings.TrimSpace(dir))
		if err != nil {
			continue
		}
		for _, e := range ents {
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".tif", ".tiff", ".gsb", ".gtx", ".byn", ".lla", ".gvb", ".las", ".los":
				return fmt.Errorf("grid file %s in PROJ search path %s: point PROJ_DATA at a directory holding only proj.db and HOME at an empty one", e.Name(), dir)
			}
		}
	}
	return nil
}

// A datum case: points in an area, transformed from src to dst by cs2cs
// with authority codes.
type datumCase struct {
	group    string
	src, dst string
	pts      [][2]float64 // in src coordinates (our order)
	toGeog   bool         // pts are longitude and latitude to project first (see run)
	lines    []string
}

// Geographic CRSs with many candidate operations, tested on a grid of
// points over their area of use.
var denseGeographic = []struct{ group, id string }{
	{"NAD83", "EPSG:4269"}, {"NAD83(HARN)", "EPSG:4152"}, {"NAD83(2011)", "EPSG:6318"},
	{"NAD83(CSRS)", "EPSG:4617"}, {"NAD27", "EPSG:4267"}, {"ED50", "EPSG:4230"},
	{"OSGB36", "EPSG:4277"}, {"DHDN", "EPSG:4314"}, {"Tokyo", "EPSG:4301"},
	{"GDA94", "EPSG:4283"}, {"S-JTSK", "EPSG:4156"}, {"Pulkovo 1942", "EPSG:4284"},
	{"NZGD49", "EPSG:4272"}, {"SAD69", "EPSG:4618"}, {"Arc 1960", "EPSG:4210"},
	{"Indian 1975", "EPSG:4240"}, {"ED50", "ESRI:104000"},
}

// Projected CRSs, tested from WGS 84 and back.
var denseProjected = []struct{ group, id string }{
	{"NAD83", "EPSG:2227"}, {"NAD83(HARN)", "EPSG:2870"}, {"NAD83(2011)", "EPSG:6420"},
	{"NAD83", "EPSG:2263"}, {"NAD83(HARN)", "EPSG:2908"}, {"NAD83", "EPSG:26910"},
	{"NAD83(HARN)", "EPSG:3740"}, {"NAD83(2011)", "EPSG:6339"}, {"NAD83", "EPSG:2278"},
	{"NAD83(HARN)", "EPSG:2919"}, {"ED50", "EPSG:23030"}, {"ED50", "EPSG:23031"},
	{"ED50", "EPSG:23032"}, {"OSGB36", "EPSG:27700"}, {"NAD27", "EPSG:26711"},
	{"NAD27", "EPSG:32040"}, {"DHDN", "EPSG:31467"}, {"Tokyo", "EPSG:30169"},
}

// Pairs of CRSs on two datums neither of which is WGS 84.
var densePairs = []struct{ group, src, dst string }{
	{"NAD83/HARN", "EPSG:4269", "EPSG:4152"}, {"NAD83/HARN", "EPSG:4152", "EPSG:4269"},
	{"NAD83/2011", "EPSG:4269", "EPSG:6318"}, {"HARN/2011", "EPSG:4152", "EPSG:6318"},
	{"NAD27/NAD83", "EPSG:4267", "EPSG:4269"}, {"ED50/ETRS89", "EPSG:4230", "EPSG:4258"},
	{"ED50/OSGB36", "EPSG:4230", "EPSG:4277"}, {"OSGB36/ED50", "EPSG:4277", "EPSG:4230"},
	{"DHDN/ETRS89", "EPSG:4314", "EPSG:4258"}, {"ED50/DHDN", "EPSG:4230", "EPSG:4314"},
	{"HARN/CSRS", "EPSG:4152", "EPSG:4617"}, {"NAD27/HARN", "EPSG:4267", "EPSG:4152"},
	{"Amersfoort/ED50", "EPSG:4289", "EPSG:4230"}, {"Tokyo/JGD2000", "EPSG:4301", "EPSG:4612"},
	{"NAD83/HARN", "EPSG:2227", "EPSG:2870"}, {"NAD83/2011", "EPSG:26910", "EPSG:6339"},
	{"NAD83/HARN", "EPSG:2263", "EPSG:2908"}, {"ED50/OSGB36", "EPSG:23031", "EPSG:27700"},
}

// CRSs whose pairs (without a direct operation between their datums)
// are checked against PROJ's operation lists.
var pivotSet = []string{"EPSG:4269", "EPSG:4152", "EPSG:6318", "EPSG:4617", "EPSG:4267",
	"EPSG:4230", "EPSG:4258", "EPSG:4277", "EPSG:4314", "EPSG:4301", "EPSG:4612", "EPSG:4283",
	"EPSG:4156", "EPSG:4284", "EPSG:4272", "EPSG:4618", "EPSG:4210", "EPSG:4240", "EPSG:4289",
	"EPSG:4326", "EPSG:4167", "EPSG:4674", "EPSG:4313", "EPSG:4275", "EPSG:4204"}

func entryOf(id string) *registry.Entry {
	auth, code, _ := strings.Cut(id, ":")
	e, _ := registry.Lookup(auth, code)
	return e
}

// grid returns nx by ny points (cell centres) over the area of use.
func grid(e *registry.Entry, nx, ny int) [][2]float64 {
	if e == nil || !e.HasArea {
		return nil
	}
	w, s, east, n := e.West, e.South, e.East, e.North
	if east < w {
		east += 360
	}
	var pts [][2]float64
	r := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			x := w + (float64(i)+0.5)*(east-w)/float64(nx)
			if x > 180 {
				x -= 360
			}
			y := s + (float64(j)+0.5)*(n-s)/float64(ny)
			pts = append(pts, [2]float64{r(x), r(y)})
		}
	}
	return pts
}

// overlap returns the points of a's grid that lie in b's area too.
func overlap(a, b *registry.Entry, nx, ny int) [][2]float64 {
	var out [][2]float64
	for _, p := range grid(a, nx, ny) {
		if b == nil || !b.HasArea {
			out = append(out, p)
			continue
		}
		x := p[0]
		in := p[1] >= b.South && p[1] <= b.North
		if b.West <= b.East {
			in = in && x >= b.West && x <= b.East
		} else {
			in = in && (x >= b.West || x <= b.East)
		}
		if in {
			out = append(out, p)
		}
	}
	return out
}

// latFirst tells whether the authority's first axis is northing (or
// southing), which is the order cs2cs uses with authority codes.
type axisCache struct {
	projinfo string
	mu       sync.Mutex
	m        map[string]bool
}

func (a *axisCache) latFirst(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v, ok := a.m[id]; ok {
		return v
	}
	cmd := exec.Command(a.projinfo, "-o", "PROJJSON", "--single-line", "-q", id)
	cmd.Env = projEnv()
	b, err := cmd.Output()
	v := false
	if err == nil {
		var j struct {
			CS struct {
				Axis []struct {
					Direction string `json:"direction"`
				} `json:"axis"`
			} `json:"coordinate_system"`
		}
		if json.Unmarshal(b, &j) == nil && len(j.CS.Axis) > 0 {
			d := j.CS.Axis[0].Direction
			v = d == "north" || d == "south"
		}
	}
	a.m[id] = v
	return v
}

// cs2cs transforms points (our order) from src to dst by authority code
// and returns them in our order; failed points are NaN.
func (g *gen) cs2csIDs(ax *axisCache, src, dst string, pts [][2]float64) [][2]float64 {
	var in strings.Builder
	sw := ax.latFirst(src)
	// the library takes degrees where the authority's unit is the grad
	uin, uout := 1.0, 1.0
	if e := entryOf(src); e != nil && e.Kind != registry.Projected && e.UnitDeg > 0 {
		uin = e.UnitDeg
	}
	if e := entryOf(dst); e != nil && e.Kind != registry.Projected && e.UnitDeg > 0 {
		uout = e.UnitDeg
	}
	for _, p := range pts {
		x, y := p[0]/uin, p[1]/uin
		if sw {
			x, y = y, x
		}
		fmt.Fprintf(&in, "%s %s\n", strconv.FormatFloat(x, 'f', -1, 64), strconv.FormatFloat(y, 'f', -1, 64))
	}
	cmd := exec.Command(g.cs2cs, "-f", "%.10f", src, dst)
	cmd.Env = projEnv()
	cmd.Stdin = strings.NewReader(in.String())
	b, err := cmd.Output()
	out := make([][2]float64, len(pts))
	for i := range out {
		out[i] = [2]float64{math.NaN(), math.NaN()}
	}
	if err != nil {
		log.Printf("cs2cs %s %s: %v", src, dst, err)
		return out
	}
	dw := ax.latFirst(dst)
	for i, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if i >= len(out) {
			break
		}
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		x, err1 := strconv.ParseFloat(f[0], 64)
		y, err2 := strconv.ParseFloat(f[1], 64)
		if err1 != nil || err2 != nil || math.IsInf(x, 0) || math.IsInf(y, 0) {
			continue
		}
		if dw {
			x, y = y, x
		}
		out[i] = [2]float64{x * uout, y * uout}
	}
	return out
}

func usable(id string) bool {
	e := entryOf(id)
	return e != nil && e.Proj != "" && !strings.Contains(e.Proj, "+axis=")
}

// datumReference writes the T lines (datum transformations against
// cs2cs with authority codes, no grids) and the L lines (PROJ's
// operation lists for pairs of datums without a direct operation).
//
//	T  group  src  dst  x  y  ox  oy
//	L  src  dst  name|name|...
func (g *gen) datumReference(out *bytes.Buffer, workers int) (int, int) {
	ax := &axisCache{projinfo: g.projinfo, m: map[string]bool{}}
	var cases []*datumCase
	// every geographic CRS to WGS 84 at three points of its area
	for _, e := range registry.All() {
		if e.Proj == "" || e.Deprecated || e.Kind != registry.Geographic || !usable(e.ID()) {
			continue
		}
		if l, ok := e.ToWGS84(); !ok || len(l.Ops) == 0 {
			continue
		}
		cases = append(cases, &datumCase{group: "sweep", src: e.ID(), dst: "EPSG:4326", pts: points(e)})
	}
	for _, d := range denseGeographic {
		cases = append(cases, &datumCase{group: d.group, src: d.id, dst: "EPSG:4326", pts: grid(entryOf(d.id), 14, 10)})
	}
	// NAD83 outside the conterminous states
	cases = append(cases, &datumCase{group: "NAD83", src: "EPSG:4269", dst: "EPSG:4326",
		pts: [][2]float64{{-157.86, 21.31}, {-155.5, 19.6}, {-176.6, 51.88}, {173.2, 52.9},
			{-66.1, 18.4}, {-149.9, 61.2}, {-122.49, 37.88}, {-80.2, 25.8}, {-70.0, 41.0}, {-60.0, 45.0}}})
	for _, d := range denseProjected {
		if !usable(d.id) {
			continue
		}
		cases = append(cases, &datumCase{group: d.group, src: "EPSG:4326", dst: d.id, pts: grid(entryOf(d.id), 8, 8), toGeog: true})
	}
	for _, d := range densePairs {
		if !usable(d.src) || !usable(d.dst) {
			continue
		}
		es, ed := entryOf(d.src), entryOf(d.dst)
		c := &datumCase{group: d.group, src: d.src, dst: d.dst}
		if es.Kind == registry.Projected {
			// points of the overlap, projected into src first
			c.pts = overlap(es, ed, 10, 10)
			c.toGeog = true
		} else {
			c.pts = overlap(es, ed, 14, 10)
		}
		cases = append(cases, c)
	}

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
	n := 0
	for _, c := range cases {
		for _, l := range c.lines {
			out.WriteString(l + "\n")
			n++
		}
	}
	return n, g.pivotLists(out)
}

func (g *gen) runDatum(ax *axisCache, c *datumCase) {
	pts := c.pts
	src, dst := c.src, c.dst
	if c.toGeog {
		if strings.HasPrefix(dst, "EPSG:4326") || entryOf(src).Kind != registry.Projected {
			// from WGS 84 to the projected CRS, then back
			res := g.cs2csIDs(ax, src, dst, pts)
			c.add(src, dst, pts, res)
			c.add(dst, src, res, g.cs2csIDs(ax, dst, src, res))
			return
		}
		// projected source: project the longitudes and latitudes with
		// the source's own geographic CRS (no datum operation)
		base := baseGeog(ax.projinfo, src)
		if base == "" {
			return
		}
		pts = g.cs2csIDs(ax, base, src, pts)
	}
	c.add(src, dst, pts, g.cs2csIDs(ax, src, dst, pts))
}

func (c *datumCase) add(src, dst string, in, out [][2]float64) {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for i := range in {
		if math.IsNaN(in[i][0]) || math.IsNaN(out[i][0]) {
			continue
		}
		c.lines = append(c.lines, strings.Join([]string{"T", c.group, src, dst,
			f(in[i][0]), f(in[i][1]), f(out[i][0]), f(out[i][1])}, "\t"))
	}
}

// baseGeog returns the ID of a projected CRS's geographic CRS.
func baseGeog(projinfo, id string) string {
	cmd := exec.Command(projinfo, "-o", "PROJJSON", "--single-line", "-q", id)
	cmd.Env = projEnv()
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	var j struct {
		Base struct {
			ID struct {
				Authority string      `json:"authority"`
				Code      json.Number `json:"code"`
			} `json:"id"`
		} `json:"base_crs"`
	}
	if json.Unmarshal(b, &j) != nil || j.Base.ID.Authority == "" {
		return ""
	}
	return j.Base.ID.Authority + ":" + j.Base.ID.Code.String()
}

// pivotLists writes PROJ's operation lists for the pairs of pivotSet
// whose datums have no direct operation (where the library builds the
// list itself, through WGS 84).
func (g *gen) pivotLists(out *bytes.Buffer) int {
	type pr struct{ a, b string }
	var prs []pr
	for _, a := range pivotSet {
		for _, b := range pivotSet {
			ea, eb := entryOf(a), entryOf(b)
			if a == b || ea == nil || eb == nil || ea.DatumKey == eb.DatumKey {
				continue
			}
			la, oka := ea.ToWGS84()
			lb, okb := eb.ToWGS84()
			if !oka || !okb || len(la.Ops) == 0 || len(lb.Ops) == 0 {
				continue
			}
			if _, _, ok := registry.DatumPair(ea.DatumKey, eb.DatumKey); ok {
				continue
			}
			prs = append(prs, pr{a, b})
		}
	}
	sort.Slice(prs, func(i, j int) bool {
		if prs[i].a != prs[j].a {
			return prs[i].a < prs[j].a
		}
		return prs[i].b < prs[j].b
	})
	n := 0
	for _, p := range prs {
		cmd := exec.Command(g.projinfo, "-s", p.a, "-t", p.b, "-o", "PROJJSON", "--single-line",
			"--spatial-test", "intersects", "--grid-check", "discard_missing")
		cmd.Env = projEnv()
		b, err := cmd.Output()
		if err != nil {
			continue
		}
		var names []string
		for _, l := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(l, "{") {
				continue
			}
			var j struct {
				Name string `json:"name"`
			}
			if json.Unmarshal([]byte(l), &j) == nil {
				names = append(names, j.Name)
			}
		}
		out.WriteString(strings.Join([]string{"L", p.a, p.b, strings.Join(names, "|")}, "\t") + "\n")
		n++
	}
	return n
}
