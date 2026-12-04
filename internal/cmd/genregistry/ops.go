// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// op is one candidate coordinate operation as projinfo lists it, reduced
// to what the library needs: identity, accuracy, area of use and the
// Helmert steps.
type op struct {
	code, name string
	acc        float64 // metres, -1 when unknown
	hasBox     bool
	w, s, e, n float64
	areaName   string
	ballpark   bool
	geocentric bool     // the pipeline goes through earth-centred coordinates
	steps      []string // encoded Helmert steps (see encodeHelmert)
	supported  bool     // representable by the library
	grid       bool     // needs a grid (only seen with --grid-check none)
	explicit   bool     // steps are the explicit sequence (see parsePipeline)
	grids      []string // grid files the operation reads
	method     string   // first method that made the operation unsupported
	// parts and partsAcc: the names and summed accuracy (-1 unknown) of
	// the steps of a concatenated operation of the database, which PROJ
	// uses in place of its own name and accuracy when it chains the
	// operation with another (createComputeMetadata flattens it).
	parts    []string
	partsAcc float64
}

// flags returns the flag letters of an O line.
func (o *op) flags() string {
	var f strings.Builder
	if strings.Contains(o.areaName, "- offshore") {
		f.WriteByte('o')
	}
	if o.areaName == "" || o.areaName == "unknown" {
		f.WriteByte('u')
	}
	if isPriorityOp(o.name) {
		f.WriteByte('p')
	}
	if o.ballpark {
		f.WriteByte('b')
	}
	if o.geocentric {
		f.WriteByte('c')
	}
	if o.explicit {
		f.WriteByte('e')
	}
	return f.String()
}

// isPriorityOp mirrors PROJ's isSpecialCaseForNAD83_to_NAD83HARN,
// isSpecialCaseForGDA94_to_WGS84 and isSpecialCaseForWGS84_to_GDA2020
// (src/coord_operation.cpp).
func isPriorityOp(name string) bool {
	for _, s := range []string{"NAD83 to NAD83(HARN) (47)", "NAD83 to NAD83(HARN) (48)",
		"NAD83 to NAD83(HARN) (49)", "NAD83 to NAD83(HARN) (50)",
		"GDA94 to WGS 84 (1)", "GDA2020 to WGS 84 (2)"} {
		if strings.Contains(name, s) {
			return true
		}
	}
	return false
}

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// line returns the O line of the operation.
func (o *op) line() string {
	var box [4]string
	if o.hasBox {
		box = [4]string{num(o.w), num(o.s), num(o.e), num(o.n)}
	}
	f := []string{"O", o.code, clean(o.name), num(o.acc),
		box[0], box[1], box[2], box[3], o.flags(), strings.Join(o.steps, ";")}
	if len(o.parts) > 0 {
		p := []string{num(o.partsAcc)}
		for _, n := range o.parts {
			p = append(p, clean(n))
		}
		f = append(f, strings.Join(p, "|"))
	}
	return strings.Join(f, "\t")
}

// projinfoEnv is the environment of every PROJ command: no network.
func projinfoEnv() []string {
	return append(os.Environ(), "PROJ_NETWORK=OFF")
}

// gridEnv is the environment of the PROJ commands that see the grids:
// PROJ_DATA set to the grid directory, no network.
func (g *generator) gridEnv() []string {
	return append(os.Environ(), "PROJ_NETWORK=OFF", "PROJ_DATA="+g.gridDir, "PROJ_LIB="+g.gridDir)
}

// checkNoGrids refuses to run when PROJ can see grid files, since the
// operation lists must be those PROJ uses without grids.
func (g *generator) checkNoGrids() error {
	cmd := exec.Command(g.projinfo, "--searchpaths")
	cmd.Env = projinfoEnv()
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("projinfo --searchpaths: %v", err)
	}
	for _, dir := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		dir = strings.TrimSpace(dir)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".tif", ".tiff", ".gsb", ".gtx", ".byn", ".lla", ".gvb", ".las", ".los", ".json":
				if e.Name() != "projjson.schema.json" && e.Name() != "deformation_model.schema.json" &&
					e.Name() != "triangulation.schema.json" {
					return fmt.Errorf("grid file %s in PROJ search path %s: run with PROJ_DATA pointing to a directory holding only proj.db (see the package documentation), or use -allow-grids", e.Name(), dir)
				}
			}
		}
	}
	return nil
}

// projJSON is the part of an operation's PROJJSON that is used.
type projJSON struct {
	Type     string     `json:"type"`
	Name     string     `json:"name"`
	ID       *jsonID    `json:"id"`
	Accuracy string     `json:"accuracy"`
	Area     string     `json:"area"`
	BBox     *jsonBBox  `json:"bbox"`
	Usages   []jsonUse  `json:"usages"`
	Steps    []projJSON `json:"steps"`
}

type jsonID struct {
	Authority string   `json:"authority"`
	Code      jsonCode `json:"code"`
}

// jsonCode is an authority code, a number for EPSG and a string for
// PROJ's own operations (PROJ:NAD83_HARN_TO_NAD83_NSRS2007_CONUS).
type jsonCode string

func (c *jsonCode) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*c = jsonCode(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*c = jsonCode(n.String())
	return nil
}

func (c jsonCode) String() string { return string(c) }

type jsonBBox struct {
	S float64 `json:"south_latitude"`
	W float64 `json:"west_longitude"`
	N float64 `json:"north_latitude"`
	E float64 `json:"east_longitude"`
}

type jsonUse struct {
	Area string    `json:"area"`
	BBox *jsonBBox `json:"bbox"`
}

// operations runs projinfo from src to dst and returns the candidate
// operations in PROJ's order. With gridCheck "discard_missing" (and no
// grids installed) that is the list proj_create_crs_to_crs works with.
func (g *generator) operations(src, dst, gridCheck string) ([]*op, error) {
	return g.operationsEnv(src, dst, gridCheck, projinfoEnv())
}

// gridOperations is operations with the grid directory visible to PROJ,
// with discard_missing: the list PROJ works with when every grid of the
// directory is installed.
func (g *generator) gridOperations(src, dst string) ([]*op, error) {
	return g.operationsEnv(src, dst, "discard_missing", g.gridEnv())
}

func (g *generator) operationsEnv(src, dst, gridCheck string, env []string) ([]*op, error) {
	cmd := exec.Command(g.projinfo, "-s", src, "-t", dst, "-o", "PROJ,PROJJSON",
		"--spatial-test", "intersects", "--grid-check", gridCheck, "--single-line")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var ops []*op
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	var cur *op
	state := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "Operation No."):
			cur = &op{acc: -1}
			ops = append(ops, cur)
			state = 1
		case cur == nil || line == "" || strings.HasPrefix(line, "---"):
		case state == 1:
			// summary: id, name, accuracy, area[, at least one grid missing]
			cur.grid = strings.HasSuffix(line, "at least one grid missing")
			state = 2
		case line == "PROJ string:":
			state = 3
		case state == 3:
			cur.parsePipeline(line)
			state = 4
		case line == "PROJJSON:":
			state = 5
		case state == 5:
			if err := cur.parseJSON(line); err != nil {
				return nil, fmt.Errorf("%s to %s: %v", src, dst, err)
			}
			state = 6
		}
	}
	return ops, sc.Err()
}

func (o *op) parseJSON(s string) error {
	var j projJSON
	if err := json.Unmarshal([]byte(s), &j); err != nil {
		return err
	}
	// The datum part of the operation: the steps that are not
	// conversions (the projection of a projected CRS).
	var parts []projJSON
	if j.Type == "ConcatenatedOperation" {
		for _, st := range j.Steps {
			if st.Type != "Conversion" {
				parts = append(parts, st)
			}
		}
	} else if j.Type != "Conversion" {
		parts = []projJSON{j}
	}
	var names []string
	for _, p := range parts {
		names = append(names, p.Name)
	}
	o.name = strings.Join(names, " + ")
	if len(parts) == 1 && parts[0].ID != nil {
		o.code = parts[0].ID.Authority + ":" + parts[0].ID.Code.String()
	}
	if j.Type == "ConcatenatedOperation" && j.ID != nil && len(parts) == len(j.Steps) && len(parts) > 1 {
		// a concatenated operation of the database: PROJ reports it under
		// its own name, code and accuracy
		o.parts = names
		o.partsAcc = 0
		for _, p := range parts {
			v, err := strconv.ParseFloat(p.Accuracy, 64)
			if err != nil || o.partsAcc < 0 {
				o.partsAcc = -1
				continue
			}
			o.partsAcc += v
		}
		o.name = j.Name
		o.code = j.ID.Authority + ":" + j.ID.Code.String()
	}
	if j.Accuracy != "" {
		if v, err := strconv.ParseFloat(j.Accuracy, 64); err == nil {
			o.acc = v
		}
	}
	o.areaName = j.Area
	box := j.BBox
	if box == nil && len(j.Usages) > 0 {
		box = j.Usages[0].BBox
		o.areaName = j.Usages[0].Area
	}
	if box != nil && !(box.W == -180 && box.E == 180 && box.S == -90 && box.N == 90) {
		o.hasBox = true
		o.w, o.s, o.e, o.n = box.W, box.S, box.E, box.N
	}
	o.ballpark = strings.Contains(o.name, "Ballpark geographic offset")
	return nil
}

// methods that are not projections: a pipeline step with one of these
// names, other than a 3 or 7 parameter helmert or a Molodensky-Badekas
// transformation, makes the operation
// unsupported.
var notConversion = map[string]bool{
	"geogoffset": true, "molodensky": true, "hgridshift": true,
	"vgridshift": true, "gridshift": true, "xyzgridshift": true, "deformation": true,
	"defmodel": true, "tinshift": true, "affine": true, "vertoffset": true, "set": true,
	"horner": true, "helmert": true, "molobadekas": true, "cart": true, "geoc": true, "topocentric": true,
}

// parsePipeline reads the Helmert steps of a PROJ pipeline. Conversions
// of the source (inverse projection) and target, axis swaps, unit
// conversions and push/pop of the height are ignored; anything else
// marks the operation unsupported.
func (o *op) parsePipeline(p string) {
	o.supported = true
	var steps []string
	if strings.HasPrefix(p, "+proj=pipeline") {
		steps = strings.Split(p, " +step ")[1:]
	} else {
		steps = []string{p}
	}
	for _, st := range steps {
		name, _, _ := parseStep(st)
		if gridMethods[name] {
			o.parseExplicit(steps)
			return
		}
	}
	seenCart := false
	for _, st := range steps {
		var name string
		params := map[string]string{}
		inv := false
		for _, w := range strings.Fields(st) {
			w = strings.TrimPrefix(w, "+")
			k, v, _ := strings.Cut(w, "=")
			switch k {
			case "proj":
				name = v
			case "inv":
				inv = true
			default:
				params[k] = v
			}
		}
		switch name {
		case "axisswap", "unitconvert", "push", "pop", "noop", "longlat", "latlong", "lonlat", "latlon":
		case "cart":
			seenCart = true
			o.geocentric = true
		case "helmert", "molobadekas":
			if name == "molobadekas" && (params["px"] == "" || params["py"] == "" || params["pz"] == "") {
				o.supported = false
				return
			}
			if !seenCart {
				o.supported = false
				return
			}
			h, ok := encodeHelmert(params, inv)
			if !ok {
				o.supported = false
				return
			}
			o.steps = append(o.steps, h)
		default:
			if notConversion[name] {
				o.supported = false
				o.method = name
				return
			}
			// a projection: the inverse one of a projected source before
			// any datum step, or a forward one at the end
			if inv == seenCart {
				o.supported = false
				return
			}
		}
	}
}

// gridMethods are the PROJ methods that read a grid.
var gridMethods = map[string]bool{"hgridshift": true, "gridshift": true, "xyzgridshift": true,
	"vgridshift": true, "deformation": true, "tinshift": true, "defmodel": true}

// parseStep splits one pipeline step into its method, parameters and
// direction.
func parseStep(st string) (name string, params map[string]string, inv bool) {
	params = map[string]string{}
	for _, w := range strings.Fields(st) {
		w = strings.TrimPrefix(w, "+")
		k, v, _ := strings.Cut(w, "=")
		switch k {
		case "proj":
			name = v
		case "inv":
			inv = true
		default:
			params[k] = v
		}
	}
	return name, params, inv
}

// parseExplicit encodes a pipeline that reads a grid as the explicit
// sequence of its datum steps, separated by ";":
//
//	P, Q           push, pop of the height (+v_3)
//	C<ellps>       geodetic to geocentric (cart) on the ellipsoid
//	E<ellps>       geocentric to geodetic (inverse cart)
//	<helmert>      a Helmert step, as encodeHelmert writes it
//	G<grids>       hgridshift with the grid list
//	S<opts>|<grids>
//	               gridshift; opts: z for +no_z_transform, q or l for
//	               +interpolation=biquadratic or bilinear
//	X<ref>|<multiplier>|<ellps>|<grids>
//	               xyzgridshift; ref i (+grid_ref=input_crs) or o
//	               (output_crs)
//
// A leading I marks an inverse grid step. <ellps> is the ellipsoid
// parameters of the step joined by ","
// (for example "ellps=GRS80"). Conversions of a projected source or
// target, axis swaps and unit conversions are left out, as in
// parsePipeline. Anything else makes the operation unsupported.
func (o *op) parseExplicit(steps []string) {
	o.explicit = true
	o.steps = nil
	seenDatum := false
	unsupported := func(name string) {
		o.supported = false
		if o.method == "" {
			o.method = name
		}
	}
	for _, st := range steps {
		name, params, inv := parseStep(st)
		switch name {
		case "axisswap", "unitconvert", "noop", "longlat", "latlong", "lonlat", "latlon":
		case "push", "pop":
			if len(params) != 1 || params["v_3"] != "" {
				unsupported(name)
				return
			}
			if _, ok := params["v_3"]; !ok {
				unsupported(name)
				return
			}
			if name == "push" {
				o.steps = append(o.steps, "P")
			} else {
				o.steps = append(o.steps, "Q")
			}
		case "cart":
			seenDatum = true
			o.geocentric = true
			var e []string
			for _, k := range []string{"ellps", "a", "b", "rf", "f", "es", "e", "R"} {
				if v, ok := params[k]; ok {
					e = append(e, k+"="+v)
				}
			}
			if len(e) == 0 || len(params) != len(e) {
				unsupported(name)
				return
			}
			if inv {
				o.steps = append(o.steps, "E"+strings.Join(e, ","))
			} else {
				o.steps = append(o.steps, "C"+strings.Join(e, ","))
			}
		case "helmert", "molobadekas":
			seenDatum = true
			if name == "molobadekas" && (params["px"] == "" || params["py"] == "" || params["pz"] == "") {
				unsupported(name)
				return
			}
			h, ok := encodeHelmert(params, inv)
			if !ok {
				unsupported(name)
				return
			}
			o.steps = append(o.steps, h)
		case "hgridshift":
			seenDatum = true
			if len(params) != 1 || params["grids"] == "" {
				unsupported(name) // time restricted variants
				return
			}
			for _, gname := range strings.Split(params["grids"], ",") {
				o.grids = append(o.grids, strings.TrimPrefix(gname, "@"))
			}
			if inv {
				o.steps = append(o.steps, "IG"+params["grids"])
			} else {
				o.steps = append(o.steps, "G"+params["grids"])
			}
		case "gridshift":
			seenDatum = true
			opts := ""
			for k, v := range params {
				switch {
				case k == "grids":
				case k == "no_z_transform" && v == "":
					opts += "z"
				case k == "interpolation" && v == "biquadratic":
					opts += "q"
				case k == "interpolation" && v == "bilinear":
					opts += "l"
				default:
					unsupported(name)
					return
				}
			}
			if params["grids"] == "" {
				unsupported(name)
				return
			}
			for _, gname := range strings.Split(params["grids"], ",") {
				o.grids = append(o.grids, strings.TrimPrefix(gname, "@"))
			}
			tok := "S" + sortChars(opts) + "|" + params["grids"]
			if inv {
				tok = "I" + tok
			}
			o.steps = append(o.steps, tok)
		case "xyzgridshift":
			seenDatum = true
			ref, mult := "i", "1"
			var e []string
			for k, v := range params {
				switch k {
				case "grids":
				case "grid_ref":
					switch v {
					case "input_crs":
					case "output_crs":
						ref = "o"
					default:
						unsupported(name)
						return
					}
				case "multiplier":
					mult = v
				case "ellps", "a", "b", "rf", "f", "es", "e", "R":
					e = append(e, k+"="+v)
				default:
					unsupported(name)
					return
				}
			}
			if params["grids"] == "" || len(e) == 0 {
				unsupported(name)
				return
			}
			sort.Strings(e)
			for _, gname := range strings.Split(params["grids"], ",") {
				o.grids = append(o.grids, strings.TrimPrefix(gname, "@"))
			}
			tok := "X" + ref + "|" + mult + "|" + strings.Join(e, ",") + "|" + params["grids"]
			if inv {
				tok = "I" + tok
			}
			o.steps = append(o.steps, tok)
		default:
			if notConversion[name] || gridMethods[name] {
				unsupported(name)
				return
			}
			// a projection: inverse before any datum step, forward after
			if inv == seenDatum {
				unsupported(name)
				return
			}
		}
	}
}

func sortChars(s string) string {
	b := []byte(s)
	sort.Slice(b, func(i, j int) bool { return b[i] < b[j] })
	return string(b)
}

// encodeHelmert writes a PROJ helmert step as "x,y,z" or
// "x,y,z,rx,ry,rz,s" or, for Molodensky-Badekas, "x,y,z,rx,ry,rz,s,px,py,pz"
// (metres, arc seconds in the position vector
// convention, ppm), with a leading "i" for an inverse step.
func encodeHelmert(p map[string]string, inv bool) (string, bool) {
	for k := range p {
		switch k {
		case "x", "y", "z", "rx", "ry", "rz", "s", "convention", "px", "py", "pz":
		default:
			return "", false // time-dependent and other variants
		}
	}
	get := func(k string) float64 {
		f, _ := strconv.ParseFloat(p[k], 64)
		return f
	}
	x, y, z := get("x"), get("y"), get("z")
	_, rot := p["rx"]
	_, ry := p["ry"]
	_, rz := p["rz"]
	_, scale := p["s"]
	prefix := ""
	if inv {
		prefix = "i"
	}
	if !rot && !ry && !rz && !scale {
		return prefix + num(x) + "," + num(y) + "," + num(z), true
	}
	rx, ryv, rzv, s := get("rx"), get("ry"), get("rz"), get("s")
	switch p["convention"] {
	case "position_vector":
	case "coordinate_frame":
		rx, ryv, rzv = -rx, -ryv, -rzv
	default:
		return "", false
	}
	vals := []string{num(x), num(y), num(z), num(rx), num(ryv), num(rzv), num(s)}
	if _, ok := p["px"]; ok {
		// Molodensky-Badekas: rotation and scale about the pivot point
		vals = append(vals, num(get("px")), num(get("py")), num(get("pz")))
	}
	return prefix + strings.Join(vals, ","), true
}

// opTable interns operations and lists of them.
type opTable struct {
	ops      []*op
	opIndex  map[string]int
	lists    []string // "flags\tidx,idx"
	listIdx  map[string]int
	pairs    []string // D lines
	nDropped int
}

func newOpTable() *opTable {
	return &opTable{opIndex: map[string]int{}, listIdx: map[string]int{}}
}

func (t *opTable) addOp(o *op) int {
	k := o.line()
	if i, ok := t.opIndex[k]; ok {
		return i
	}
	t.ops = append(t.ops, o)
	t.opIndex[k] = len(t.ops) - 1
	return len(t.ops) - 1
}

// addList interns a list of supported operations with its flags and
// returns its index.
func (t *opTable) addList(ops []*op, flags string) int {
	var idx []string
	for _, o := range ops {
		idx = append(idx, strconv.Itoa(t.addOp(o)))
	}
	k := flags + "\t" + strings.Join(idx, ",")
	if i, ok := t.listIdx[k]; ok {
		return i
	}
	t.lists = append(t.lists, k)
	t.listIdx[k] = len(t.lists) - 1
	return len(t.lists) - 1
}

// candidates splits projinfo's list into the supported operations and
// the flags of the list: x when an operation had to be left out.
func candidates(ops []*op) ([]*op, string) {
	var keep []*op
	flags := ""
	for _, o := range ops {
		if !o.supported {
			if !strings.Contains(flags, "x") {
				flags += "x"
			}
			continue
		}
		keep = append(keep, o)
	}
	return keep, flags
}

// hasGridOp reports whether PROJ knows a grid-based operation (among the
// ones listed with --grid-check none).
func hasGridOp(ops []*op) bool {
	for _, o := range ops {
		if o.grid && !o.ballpark {
			return true
		}
	}
	return false
}
