package history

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
