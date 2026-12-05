package garminsync

// NewGarminAt is NewGarmin against a local test server.
var NewGarminAt = newGarmin

// CountRequest counts one request, for fakes that send none.
func CountRequest(counter *RequestCounter) { counter.count.Add(1) }
