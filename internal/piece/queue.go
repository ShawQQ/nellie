package piece

import (
	"fmt"
	"slices"
	"sync"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

type PieceQueue struct {
	mu        sync.Mutex
	pieces    []*piece
	peers     map[peer.PeerId]*peer.Bitfield
	completed *peer.Bitfield
	remaining int
	order     func(a *piece, b *piece) int
	changed   chan struct{}
	has       []uint32 //pezzi completati
	done      chan struct{}
}

func NewPieceQueue(m *torrent.TorrentMetadata) (*PieceQueue, error) {
	if m == nil {
		return nil, &PieceError{Msg: "metadata is nil"}
	}
	if m.Info.PieceLength <= 0 || m.TotalSize == 0 {
		return nil, &PieceError{Msg: "invalid piece size in metadata"}
	}
	length := uint64(m.Info.PieceLength)
	count := int((m.TotalSize-1)/length + 1)
	q := &PieceQueue{
		pieces:    make([]*piece, count),
		peers:     make(map[peer.PeerId]*peer.Bitfield),
		completed: peer.NewBitfield(count),
		remaining: count,
		order:     compare,
		changed:   make(chan struct{}),
		done:      make(chan struct{}),
	}
	for i := range q.pieces {
		q.pieces[i] = newPiece(i, min(length, m.TotalSize-uint64(i)*length))
	}
	return q, nil
}

// registra un peer a cui è possibile richiedere i pezzi contenuti in questa coda
func (q *PieceQueue) AddPeer(p *peer.Peer) error {
	if p == nil {
		return &PieceError{Msg: "tried to add nil peer"}
	}
	if err := p.Validate(); err != nil {
		return &PieceError{Msg: "invalid peer"}
	}
	has := peer.NewBitfield(len(q.pieces)) //copia del bitfield di peer che verrà gestita dalla coda
	copy(has.Bits, p.Bitfield.Bits)

	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.peers[p.PeerId]
	if ok {
		return &PieceError{Msg: fmt.Sprintf("peer %s already added", p.PeerId)}
	}
	q.peers[p.PeerId] = has
	for i, pc := range q.pieces {
		if has.HasPiece(i) {
			pc.availability++
		}
	}
	q.notify()
	return nil
}

func (q *PieceQueue) Have(id peer.PeerId, index uint32) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	has, err := q.inQueue(id)
	if err != nil {
		return err
	}
	p, err := q.piece(index)
	if err != nil {
		return err
	}
	if !has.HasPiece(p.index) {
		has.SetPiece(p.index)
		p.availability++
		q.notify()
	}
	return nil
}

func (q *PieceQueue) RemovePeer(id peer.PeerId) {
	q.mu.Lock()
	defer q.mu.Unlock()
	has, ok := q.peers[id]
	if !ok { //il peer già non è presente nella coda
		return
	}
	for i, p := range q.pieces {
		p.releaseAll(id)
		if has.HasPiece(i) {
			p.availability--
		}
	}
	delete(q.peers, id)
	q.notify()
}

func (q *PieceQueue) Interesting(id peer.PeerId) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	has, ok := q.peers[id]
	if !ok {
		return false
	}
	for i := range q.pieces {
		if has.HasPiece(i) && !q.completed.HasPiece(i) {
			return true
		}
	}
	return false
}

func (q *PieceQueue) Acquire(id peer.PeerId, n int) ([]peer.BlockRequest, <-chan struct{}, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.remaining == 0 {
		return nil, nil, ErrCompleted
	}
	has, err := q.inQueue(id)
	if err != nil {
		return nil, nil, err
	}
	res := make([]peer.BlockRequest, 0)
	for len(res) < n {
		p := q.next(has)
		if p == nil {
			break
		}
		res = append(res, p.reserve(id, n-len(res))...)
	}
	return res, q.changed, nil
}

func (q *PieceQueue) Receive(id peer.PeerId, block *peer.Block, store StoreFunc) (bool, error) {
	if block == nil || store == nil {
		return false, &PieceError{Msg: "invalid block to store"}
	}
	p, i, err := q.claim(id, block)
	if err != nil {
		return false, err
	}
	err = store(block)

	q.mu.Lock()
	defer q.mu.Unlock()
	if err != nil { //problema di scrittura del blocco
		p.blocks[i] = blockState{}
		p.free++
		q.notify()
		return false, err
	}
	p.missing--
	return p.missing == 0, nil
}

func (q *PieceQueue) Release(id peer.PeerId, req peer.BlockRequest) {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.piece(req.Index)
	if err != nil {
		return
	}
	i, ok := p.pending(id, req)
	if ok {
		p.release(i)
		q.notify()
	}
}

func (q *PieceQueue) ReleaseAll(id peer.PeerId) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, p := range q.pieces {
		p.releaseAll(id)
	}
	q.notify()
}

func (q *PieceQueue) Complete(index uint32) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.verifiable(index)
	if err != nil {
		return err
	}
	q.completed.SetPiece(p.index)
	q.remaining--
	q.has = append(q.has, index)
	if q.remaining == 0 {
		close(q.done)
	}
	q.notify()
	return nil
}

func (q *PieceQueue) Reset(index uint32) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.verifiable(index)
	if err != nil {
		return err
	}
	p.reset()
	q.notify()
	return nil
}

func (q *PieceQueue) Done() <-chan struct{} {
	return q.done
}

func (q *PieceQueue) SetPriority(index uint32, priority uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.piece(index)
	if err != nil {
		return err
	}
	p.priority = priority
	return nil
}

func (q *PieceQueue) State(index uint32) (PieceState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.piece(index)
	if err != nil {
		return StateMissing, err
	}
	switch {
	case q.completed.HasPiece(p.index):
		return StateAvailable, nil
	case p.missing == 0:
		return StateVerifying, nil
	case p.free < uint64(len(p.blocks)):
		return StateDownloading, nil
	default:
		return StateMissing, nil
	}
}

func (q *PieceQueue) Contributors(index uint32) ([]peer.PeerId, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.piece(index)
	if err != nil {
		return nil, err
	}
	res := make([]peer.PeerId, 0)
	for _, b := range p.blocks {
		if b.received && !slices.Contains(res, b.owner) {
			res = append(res, b.owner)
		}
	}
	return res, nil
}

func (q *PieceQueue) Changed() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.changed
}

func (q *PieceQueue) Available() (*peer.Bitfield, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	has := peer.NewBitfield(len(q.pieces))
	copy(has.Bits, q.completed.Bits)
	return has, len(q.has)
}

// ritorna pezzi completati dopo cursor
func (q *PieceQueue) CompletedSince(cursor int) ([]uint32, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	cursor = max(0, min(cursor, len(q.has)))
	return slices.Clone(q.has[cursor:]), len(q.has)
}

// TODO: O(n)? capire se è un problema
func (q *PieceQueue) next(has *peer.Bitfield) *piece {
	var best *piece
	for _, p := range q.pieces {
		if p.free == 0 || !has.HasPiece(p.index) {
			continue
		}
		if best == nil || q.order(p, best) < 0 {
			best = p
		}
	}
	return best
}

func (q *PieceQueue) claim(id peer.PeerId, block *peer.Block) (*piece, int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.piece(block.Index)
	if err != nil {
		return nil, 0, err
	}
	pending := peer.BlockRequest{
		Index:  block.Index,
		Begin:  block.Begin,
		Length: uint32(len(block.Data)),
	}
	i, ok := p.pending(id, pending)
	if !ok {
		return nil, 0, ErrNotRequested
	}
	p.blocks[i].received = true
	p.inflight--
	return p, i, nil
}

// funzione di utilità per controllare se un peer è in coda
func (q *PieceQueue) inQueue(id peer.PeerId) (*peer.Bitfield, error) {
	has, ok := q.peers[id]
	if !ok {
		return nil, &PieceError{Msg: fmt.Sprintf("peer %s is not in queue", id)}
	}
	return has, nil
}

// idem per piece
func (q *PieceQueue) piece(index uint32) (*piece, error) {
	if uint64(index) >= uint64(len(q.pieces)) {
		return nil, &PieceError{Msg: fmt.Sprintf("piece index %d out of range", index)}
	}
	return q.pieces[index], nil
}

func (q *PieceQueue) verifiable(index uint32) (*piece, error) {
	p, err := q.piece(index)
	if err != nil {
		return nil, err
	}
	if p.missing != 0 || q.completed.HasPiece(p.index) {
		return nil, &PieceError{Msg: fmt.Sprintf("piece %d is not ready for verification", p.index)}
	}
	return p, nil
}

func (q *PieceQueue) notify() {
	close(q.changed)
	q.changed = make(chan struct{})
}
