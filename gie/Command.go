// Copyright (C) 2018, Michael P. Gerlek (Flaxen Consulting)
//
// Portions of this code were derived from the PROJ.4 software
// In keeping with the terms of the PROJ.4 project, this software
// is provided under the MIT-style license in `LICENSE.md` and may
// additionally be subject to the copyrights of the PROJ.4 authors.

package gie

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/go-spatial/proj/core"
	"github.com/go-spatial/proj/mlog"
	"github.com/go-spatial/proj/support"
)

// the 4 input (or output) values, although
// we only support 2D (a,b) right now
type coord struct {
	a, b, c, d float64 // lam,phi or x,y
}

type checkKind int

const (
	checkExpect checkKind = iota
	checkFailure
	checkRoundtrip
)

// represents a single check of the operation against the input most
// recently accepted
type testcase struct {
	kind         checkKind
	inv          bool
	accept       coord
	expect       coord
	tolerance    float64
	count        int
	roundtripTol float64
}

// Command holds a set of testcases
//
// As the gie file is read, the current Command object
// gets modified, testcases get added, etc.
type Command struct {
	ProjString      string
	tolerance       float64
	testcases       []testcase
	invFlag         bool
	accept          coord
	hasAccept       bool
	completeFailure bool
	File            string
	Line            int
}

// NewCommand returns a new Command
func NewCommand(file string, line int, ps string) *Command {
	c := &Command{
		ProjString: ps,
		testcases:  []testcase{},
		File:       file,
		Line:       line,
		tolerance:  0.5 * unitsValue("mm"),
	}
	//mlog.Printf("OPERATION: %s", ps)
	return c
}

// ProjectionName returns the name of the projection used in this test
func (c *Command) ProjectionName() string {
	s := c.ProjString
	for {
		t := strings.Replace(s, "\t", " ", -1)
		t = strings.Replace(t, "  ", " ", -1)
		t = strings.Replace(t, " =", "=", -1)
		t = strings.Replace(t, "= ", "=", -1)
		if s == t {
			break
		}
		s = t
	}

	toks := strings.Fields(s)
	for _, tok := range toks {
		if tok[0:1] == "+" {
			tok = tok[1:]
		}
		if strings.HasPrefix(tok, "proj=") {
			return tok[5:]
		}
	}
	return "UNKNOWN"
}

func (c *Command) setDirection(s1 string) {
	if s1 == "inverse" {
		c.invFlag = true
	} else if s1 == "forward" {
		c.invFlag = false
	} else {
		panic(s1)
	}
}

func parseCoord(s1, s2, s3, s4 string) coord {
	vals := [4]float64{}
	for i, s := range []string{s1, s2, s3, s4} {
		v, err := strconv.ParseFloat(strings.Replace(s, "_", "", -1), 64)
		if err != nil {
			panic(err)
		}
		vals[i] = v
	}
	return coord{vals[0], vals[1], vals[2], vals[3]}
}

func (c *Command) setAccept(s1, s2, s3, s4 string) {
	c.accept = parseCoord(s1, s2, s3, s4)
	c.hasAccept = true
}

// addCheck records a check against the most recently accepted input,
// as gie does: every expect or roundtrip line is its own check.
func (c *Command) addCheck(tc testcase) {
	if !c.hasAccept {
		return
	}
	tc.inv = c.invFlag
	tc.accept = c.accept
	tc.tolerance = c.tolerance
	c.testcases = append(c.testcases, tc)
}

func (c *Command) setExpectFailure() {
	if !c.hasAccept {
		c.completeFailure = true
		return
	}
	c.addCheck(testcase{kind: checkFailure})
}

func (c *Command) setExpect(s1, s2, s3, s4 string) {
	c.addCheck(testcase{kind: checkExpect, expect: parseCoord(s1, s2, s3, s4)})
}

// setRoundtrip records a roundtrip check; with no tolerance given, the
// tolerance in force is used, as in gie.
func (c *Command) setRoundtrip(s1, s2, s3 string) {
	count, err := strconv.Atoi(s1)
	if err != nil {
		panic(err)
	}
	delta := c.tolerance
	if s2 != "" {
		v, err := strconv.ParseFloat(s2, 64)
		if err != nil {
			panic(err)
		}
		delta = v / unitsValue(s3)
	}
	c.addCheck(testcase{kind: checkRoundtrip, count: count, roundtripTol: delta})
}

func (c *Command) setTolerance(s1, s2 string) {
	v, err := strconv.ParseFloat(s1, 64)
	if err != nil {
		panic(err)
	}

	c.tolerance = v / unitsValue(s2)
}

func unitsValue(s string) float64 {
	switch s {
	case "*":
		return 1.0
	case "cm":
		return 100.0
	case "nm":
		return 1.0e9
	case "um":
		return 1.0e6
	case "mm":
		return 1000.0
	case "m":
		return 1.0
	}
	panic(s)
}

// Execute runs the testcases
//
// First it parses the proj string, then it creates the coordinate system,
// then it executes the operation for each of the inputs.
func (c *Command) Execute() error {

	ps, err := support.NewProjString(c.ProjString)
	if err != nil {
		if c.completeFailure {
			return nil
		}
		return err
	}

	_, opx, err := core.NewSystem(ps)
	if err != nil {
		if c.completeFailure {
			return nil
		}
		return err
	}
	if c.completeFailure {
		return fmt.Errorf("expected the operation to fail")
	}

	op := opx.(core.IConvertLPToXY)

	for _, tc := range c.testcases {
		switch tc.kind {
		case checkFailure:
			err = c.executeFailure(tc, op)
		case checkExpect:
			if tc.inv {
				err = c.executeInverseOnce(tc, op)
			} else {
				err = c.executeForwardOnce(tc, op)
			}
		case checkRoundtrip:
			err = c.executeRoundtrip(tc, op)
		}
		if err != nil {
			return err
		}
	}

	return nil
}

func isHuge(v float64) bool {
	return v == math.MaxFloat64 || math.IsInf(v, 0) || math.IsNaN(v)
}

// executeFailure passes when the operation reports an error, or returns
// the HUGE_VAL marker, for the accepted input.
func (c *Command) executeFailure(tc testcase, op core.IConvertLPToXY) error {
	if tc.inv {
		output, err := op.Inverse(&core.CoordXY{X: tc.accept.a, Y: tc.accept.b})
		if err != nil || isHuge(output.Lam) {
			return nil
		}
	} else {
		input := &core.CoordLP{Lam: support.DDToR(tc.accept.a), Phi: support.DDToR(tc.accept.b)}
		output, err := op.Forward(input)
		if err != nil || isHuge(output.X) {
			return nil
		}
	}
	return fmt.Errorf("expected failure")
}

func (c *Command) executeForwardOnce(tc testcase, op core.IConvertLPToXY) error {
	input := &core.CoordLP{Lam: support.DDToR(tc.accept.a), Phi: support.DDToR(tc.accept.b)}
	output, err := op.Forward(input)
	if err != nil {
		return err
	}

	ok1 := check(tc.expect.a, output.X, tc.tolerance)
	ok2 := check(tc.expect.b, output.Y, tc.tolerance)
	if !ok1 || !ok2 {
		return fmt.Errorf("delta failed")
	}
	return nil
}

// executeInverseOnce compares angles, so the linear tolerance is turned
// into degrees on the sphere of the ellipsoid's major axis, as gie does
// for angular output.
func (c *Command) executeInverseOnce(tc testcase, op core.IConvertLPToXY) error {
	output, err := op.Inverse(&core.CoordXY{X: tc.accept.a, Y: tc.accept.b})
	if err != nil {
		return err
	}

	a := op.GetSystem().Ellipsoid.A
	lam, phi := support.RToDD(output.Lam), support.RToDD(output.Phi)
	d := lpDist(a, tc.expect.a, tc.expect.b, lam, phi)
	if d > tc.tolerance {
		mlog.Printf("TEST FAILED: expected %f %f, got %f %f (%g m)",
			tc.expect.a, tc.expect.b, lam, phi, d)
		return fmt.Errorf("delta failed")
	}
	return nil
}

// lpDist is the distance in metres between two points given in degrees,
// on a sphere of radius a (enough for the small distances checked here).
func lpDist(a, lam1, phi1, lam2, phi2 float64) float64 {
	dlam := support.DDToR(lam2-lam1) * math.Cos(support.DDToR(phi1))
	dphi := support.DDToR(phi2 - phi1)
	return a * math.Hypot(dlam, dphi)
}

// executeRoundtrip runs the forward and inverse operations count times
// from the accepted input and checks how far the result has drifted.
func (c *Command) executeRoundtrip(tc testcase, op core.IConvertLPToXY) error {
	a := op.GetSystem().Ellipsoid.A
	if tc.inv {
		xy := core.CoordXY{X: tc.accept.a, Y: tc.accept.b}
		for i := 0; i < tc.count; i++ {
			lp, err := op.Inverse(&xy)
			if err != nil {
				return err
			}
			out, err := op.Forward(lp)
			if err != nil {
				return err
			}
			xy = *out
		}
		if d := math.Hypot(xy.X-tc.accept.a, xy.Y-tc.accept.b); d > tc.roundtripTol {
			return fmt.Errorf("roundtrip deviation %g m", d)
		}
		return nil
	}

	lp := core.CoordLP{Lam: support.DDToR(tc.accept.a), Phi: support.DDToR(tc.accept.b)}
	for i := 0; i < tc.count; i++ {
		xy, err := op.Forward(&lp)
		if err != nil {
			return err
		}
		out, err := op.Inverse(xy)
		if err != nil {
			return err
		}
		lp = *out
	}
	d := lpDist(a, tc.accept.a, tc.accept.b, support.RToDD(lp.Lam), support.RToDD(lp.Phi))
	if d > tc.roundtripTol {
		return fmt.Errorf("roundtrip deviation %g m", d)
	}
	return nil
}

func check(expect, actual, tolerance float64) bool {

	diff := math.Abs(expect - actual)

	if diff > tolerance {
		mlog.Printf("TEST FAILED")
		mlog.Printf("expected:  %f", expect)
		mlog.Printf("actual:    %f", actual)
		mlog.Printf("tolerance: %f", tolerance)
		mlog.Printf("diff:      %f", diff)
		return false
	}
	return true
}
