package queue

import "sync"

type pieceState uint8

const (
	piecePending pieceState = iota
	pieceInFlight
	pieceComplete
)

type PieceQueue struct {
	mu        sync.Mutex
	state     []pieceState
	pending   []int
	inFlight  int
	completed int
	changed   chan struct{}
}

func NewPieceQueue(numPieces int) *PieceQueue {
	if numPieces <= 0 {
		numPieces = 1
	}
	q := &PieceQueue{
		state:   make([]pieceState, numPieces),
		pending: make([]int, numPieces),
		changed: make(chan struct{}),
	}
	for i := range q.pending {
		q.pending[i] = i
	}
	return q
}
