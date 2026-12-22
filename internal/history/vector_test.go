package history_test

import (
	"math"
	"slices"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/history"
)

func TestEncodeDecode(t *testing.T) {
	vector := []float32{
		0,
		1.5,
		-2.25,
		math.MaxFloat32,
	}

	blob := history.Encode(vector)

	if len(blob) != 16 {
		t.Fatalf("len(blob) = %d, want 16", len(blob))
	}
	if want := []byte{0x00, 0x00, 0xc0, 0x3f}; !slices.Equal(blob[4:8], want) {
		t.Errorf("1.5 = % x, want % x (float32 little-endian)", blob[4:8], want)
	}
	if got := history.Decode(blob); !slices.Equal(got, vector) {
		t.Errorf("Decode = %v, want %v", got, vector)
	}
}
