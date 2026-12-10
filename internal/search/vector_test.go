package search_test

import (
	"math"
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/search"
)

func TestEncodeDecode(t *testing.T) {
	vector := []float32{
		0,
		1.5,
		-2.25,
		math.MaxFloat32,
	}

	blob := search.Encode(vector)

	if len(blob) != 16 {
		t.Fatalf("len(blob) = %d, want 16", len(blob))
	}
	if want := []byte{0x00, 0x00, 0xc0, 0x3f}; !slices.Equal(blob[4:8], want) {
		t.Errorf("1.5 = % x, want % x (float32 little-endian)", blob[4:8], want)
	}
	if got := search.Decode(blob); !slices.Equal(got, vector) {
		t.Errorf("Decode = %v, want %v", got, vector)
	}
}

func TestCosine(t *testing.T) {
	tests := []struct {
		name          string
		first, second []float32
		want          float64
	}{
		{"same", []float32{1, 2, 3}, []float32{1, 2, 3}, 1},
		{"same direction", []float32{1, 2, 3}, []float32{2, 4, 6}, 1},
		{"orthogonal", []float32{1, 0}, []float32{0, 1}, 0},
		{"opposite", []float32{1, 1}, []float32{-1, -1}, -1},
		{"45 degrees", []float32{1, 0}, []float32{1, 1}, math.Sqrt2 / 2},
		{"second shorter", []float32{1, 2, 3}, []float32{1, 2}, 0},
		{"second longer", []float32{1, 2}, []float32{1, 2, 3}, 0},
	}
	for _, test := range tests {
		if got := search.Cosine(test.first, test.second); math.Abs(got-test.want) > 1e-9 {
			t.Errorf("%s: Cosine = %v, want %v", test.name, got, test.want)
		}
	}
}
