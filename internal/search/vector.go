// Package search scores the embedded pieces of past talk against a query.
package search

import "math"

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
