package pool

import (
	"slices"
	"sync"

	"github.com/ShawQQ/nellie/internal/peer"
)

const maxPeerRequests = 16

// coda per mantenere le richieste inviate dai peer. Per non bloccare il thread principale del worker in scrittura
type OutQueue struct {
	mu       sync.Mutex
	control  []*peer.Message
	requests []*peer.BlockRequest
	limit    int
	wake     chan struct{}
}

func NewOutQueue(limit int) *OutQueue {
	return &OutQueue{
		limit: limit,
		wake:  make(chan struct{}, 1),
	}
}

func (o *OutQueue) EnqueueMessage(m *peer.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.control) >= o.limit {
		return &PoolError{Msg: "inactive peer"}
	}
	o.control = append(o.control, m)
	o.Signal()
	return nil
}

func (o *OutQueue) EnqueueRequest(r *peer.BlockRequest) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.requests) >= maxPeerRequests {
		return &PoolError{Msg: "too many pending request from peer"}
	}
	o.requests = append(o.requests, r)
	o.Signal()
	return nil
}

func (o *OutQueue) RemoveRequest(r *peer.BlockRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.requests = slices.DeleteFunc(o.requests, func(q *peer.BlockRequest) bool {
		return q == r
	})
}

func (o *OutQueue) ClearRequest() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.requests = make([]*peer.BlockRequest, 0)
}

// estrai il primo elemento di questa coda
// prima vengono estratti tutti i messaggi
// poi le richieste
func (o *OutQueue) Dequeue() (*peer.Message, *peer.BlockRequest, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.control) > 0 { //ci sono messaggi
		m := o.control[0]
		o.control = o.control[1:]
		return m, nil, true
	}
	if len(o.requests) > 0 {
		r := o.requests[0]
		o.requests = o.requests[1:]
		return nil, r, true
	}
	return nil, nil, false
}

func (o *OutQueue) Signal() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}
