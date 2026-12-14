package history

// Waker tells the embedder new pieces were saved. Chat and memories wake it
// after each saved row; the embedder listens.
type Waker struct {
	// signal holds one pending wake: wakes while one is pending add nothing.
	signal chan struct{}
}

// NewWaker returns a waker nobody has woken yet.
func NewWaker() *Waker {
	return &Waker{signal: make(chan struct{}, 1)}
}

// Wake asks the embedder to embed the pending pieces. It never blocks.
func (waker *Waker) Wake() {
	select {
	case waker.signal <- struct{}{}:
	default:
	}
}
