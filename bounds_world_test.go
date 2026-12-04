package proj

import (
	"math"
	"testing"
)

// A rectangle that covers nearly the whole globe is not one that crosses
// the antimeridian the short way round.
func TestTransformBoundsWorld(t *testing.T) {
	merc, err := FromEPSG(3857)
	if err != nil {
		t.Fatal(err)
	}
	wgs, err := FromEPSG(4326)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTransformer(merc, wgs)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		in   Bounds
		want Bounds
	}{
		{"almost the world", Bounds{-20026376.39, -20048966.10, 20026376.39, 20048966.10}, Bounds{-179.9, -85.06, 179.9, 85.06}},
		{"west half", Bounds{-20026376.39, -1e6, 0, 1e6}, Bounds{-179.9, -8.9466, 0, 8.9466}},
		{"over the antimeridian", Bounds{19e6, -1e6, 21e6, 1e6}, Bounds{170.6799, -8.9466, -171.3538, 8.9466}},
	}
	for _, tc := range tests {
		got, err := tr.TransformBounds(tc.in, 0)
		if err != nil {
			t.Errorf("%v: %v", tc.name, err)
			continue
		}
		for i, d := range []float64{got.MinX - tc.want.MinX, got.MinY - tc.want.MinY, got.MaxX - tc.want.MaxX, got.MaxY - tc.want.MaxY} {
			if math.Abs(d) > 1e-3 {
				t.Errorf("%v: got %v, want %v (value %v)", tc.name, got, tc.want, i)
				break
			}
		}
	}
}
