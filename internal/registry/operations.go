// Copyright (C) 2026, the go-spatial/proj contributors
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package registry

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed" // for the operations table
	"fmt"
	"strconv"
	"strings"
)

//go:embed operations.tsv.gz
var opsData []byte

// Operation is a coordinate operation between two datums that can be
// carried out without grids: a sequence of Helmert steps (possibly none,
// a null transformation) or a ballpark geographic offset.
type Operation struct {
	Code string // "EPSG:1188", or a derived code; "" for operations PROJ builds
	Name string
	// Accuracy in metres; negative when unknown.
	Accuracy float64
	// Area of use in degrees; HasArea is false when the operation applies
	// to the whole world. West may be greater than East when the area
	// crosses the antimeridian.
	West, South, East, North float64
	HasArea                  bool
	// Offshore is true when the area's name says it is offshore, and
	// UnknownArea when it has no name; PROJ's choice of an operation for
	// a point takes both into account.
	Offshore, UnknownArea bool
	// Priority marks the operations PROJ prefers among equals.
	Priority bool
	// Ballpark: no known transformation; geographic coordinates are kept.
	Ballpark bool
	// Geocentric is true when the operation goes through earth-centred
	// coordinates (always, except for ballpark offsets and null
	// transformations between datums on the same ellipsoid).
	Geocentric bool
	Steps      []Step
}

// Step is one Helmert transformation in earth-centred coordinates.
type Step struct {
	// T is the translation in metres.
	T [3]float64
	// R is the rotation in arc seconds (position vector convention) and S
	// the scale difference in parts per million.
	R [3]float64
	S float64
	// P is the pivot point of a Molodensky-Badekas transformation (zero
	// otherwise).
	P [3]float64
	// Seven is false for a translation only.
	Seven   bool
	Inverse bool
}

// OpList is the list of operations PROJ chooses from, in its order.
type OpList struct {
	Ops []*Operation
	// Flags: Dropped is set in the list flags when PROJ lists an
	// operation this package cannot carry out (left out of Ops).
	Flags Flags
}

type opTable struct {
	ops   []*Operation
	lists []*OpList
	pairs map[string]*OpList // "A B" with A < B
}

func (t *table) parseOps(gz []byte) error {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return fmt.Errorf("registry: operations: %v", err)
	}
	t.ot.pairs = map[string]*OpList{}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	line := 0
	for sc.Scan() {
		line++
		s := sc.Text()
		if strings.HasPrefix(s, "#") || s == "" {
			continue
		}
		f := strings.Split(s, "\t")
		bad := func(err error) error { return fmt.Errorf("registry: operations line %d: %v", line, err) }
		switch f[0] {
		case "O":
			if len(f) != 10 {
				return bad(fmt.Errorf("%d fields", len(f)))
			}
			o, err := parseOp(f)
			if err != nil {
				return bad(err)
			}
			t.ot.ops = append(t.ot.ops, o)
		case "L":
			if len(f) != 3 {
				return bad(fmt.Errorf("%d fields", len(f)))
			}
			l := &OpList{Flags: parseFlags(f[1])}
			if f[2] != "" {
				for _, x := range strings.Split(f[2], ",") {
					i, err := strconv.Atoi(x)
					if err != nil || i < 0 || i >= len(t.ot.ops) {
						return bad(fmt.Errorf("operation %q", x))
					}
					l.Ops = append(l.Ops, t.ot.ops[i])
				}
			}
			t.ot.lists = append(t.ot.lists, l)
		case "D":
			if len(f) != 4 {
				return bad(fmt.Errorf("%d fields", len(f)))
			}
			i, err := strconv.Atoi(f[3])
			if err != nil || i < 0 || i >= len(t.ot.lists) {
				return bad(fmt.Errorf("list %q", f[3]))
			}
			t.ot.pairs[f[1]+" "+f[2]] = t.ot.lists[i]
		default:
			return bad(fmt.Errorf("record %q", f[0]))
		}
	}
	return sc.Err()
}

func parseOp(f []string) (*Operation, error) {
	o := &Operation{Code: f[1], Name: f[2]}
	var err error
	if o.Accuracy, err = strconv.ParseFloat(f[3], 64); err != nil {
		return nil, err
	}
	if f[4] != "" {
		var v [4]float64
		for i := range v {
			if v[i], err = strconv.ParseFloat(f[4+i], 64); err != nil {
				return nil, err
			}
		}
		o.West, o.South, o.East, o.North, o.HasArea = v[0], v[1], v[2], v[3], true
	}
	for _, c := range f[8] {
		switch c {
		case 'o':
			o.Offshore = true
		case 'u':
			o.UnknownArea = true
		case 'p':
			o.Priority = true
		case 'b':
			o.Ballpark = true
		case 'c':
			o.Geocentric = true
		}
	}
	if f[9] != "" {
		for _, s := range strings.Split(f[9], ";") {
			var st Step
			if strings.HasPrefix(s, "i") {
				st.Inverse = true
				s = s[1:]
			}
			parts := strings.Split(s, ",")
			v := make([]float64, len(parts))
			for i, p := range parts {
				if v[i], err = strconv.ParseFloat(p, 64); err != nil {
					return nil, err
				}
			}
			switch len(v) {
			case 3:
			case 7, 10:
				st.Seven = true
				st.R = [3]float64{v[3], v[4], v[5]}
				st.S = v[6]
				if len(v) == 10 {
					st.P = [3]float64{v[7], v[8], v[9]}
				}
			default:
				return nil, fmt.Errorf("step %q", s)
			}
			st.T = [3]float64{v[0], v[1], v[2]}
			o.Steps = append(o.Steps, st)
		}
	}
	return o, nil
}

// ToWGS84 returns the operations PROJ chooses from, without grids, to
// transform from the entry's CRS to WGS 84 (EPSG:4326), in PROJ's order.
// The list is empty when the CRS is on WGS 84 itself; ok is false when no
// list is known (PROJ could not build the CRS).
func (e *Entry) ToWGS84() (list *OpList, ok bool) {
	if e.opList == -2 {
		return &OpList{}, true
	}
	if e.opList < 0 {
		return nil, false
	}
	return load().ot.lists[e.opList], true
}

// DatumPair returns the operations PROJ chooses from, without grids,
// between the geographic CRSs of two datums (keys as in Entry.DatumKey)
// that the database links directly. The operations go from a to b
// unless reversed is true, in which case they go from b to a and must be
// applied inverted, last step first.
func DatumPair(a, b string) (list *OpList, reversed, ok bool) {
	t := load()
	if a < b {
		list, ok = t.ot.pairs[a+" "+b]
		return list, false, ok
	}
	list, ok = t.ot.pairs[b+" "+a]
	return list, true, ok
}
