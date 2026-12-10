// Package search embeds the searchable pieces of past talk in the background
// and scores them against a query.
package search

import (
	"encoding/binary"
	"math"
)

// float32Size is the bytes of one stored vector value.
const float32Size = 4

// Encode turns vector into its stored form: float32 values, little-endian.
func Encode(vector []float32) []byte {
	blob := make([]byte, 0, len(vector)*float32Size)
	for _, value := range vector {
		blob = binary.LittleEndian.AppendUint32(blob, math.Float32bits(value))
	}
	return blob
}

// Decode is the reverse of Encode.
func Decode(blob []byte) []float32 {
	vector := make([]float32, len(blob)/float32Size)
	for index := range vector {
		vector[index] = math.Float32frombits(binary.LittleEndian.Uint32(blob[index*float32Size:]))
	}
	return vector
}

// Cosine returns the cosine similarity of two vectors of the same length:
// 1 for the same direction, 0 for orthogonal ones. Vectors of different
// lengths score 0.
func Cosine(first, second []float32) float64 {
	if len(first) != len(second) {
		return 0
	}
	var dot, firstNorm, secondNorm float64
	for index, value := range first {
		dot += float64(value) * float64(second[index])
		firstNorm += float64(value) * float64(value)
		secondNorm += float64(second[index]) * float64(second[index])
	}
	return dot / math.Sqrt(firstNorm*secondNorm)
}
