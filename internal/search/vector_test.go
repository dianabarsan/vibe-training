package search_test

import (
	"math"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/search"
)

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
