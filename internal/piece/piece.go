package piece

import (
	"cmp"

	"github.com/ShawQQ/nellie/internal/peer"
)

type PieceState uint8

const (
	StateMissing PieceState = iota
	StateDownloading
	StateVerifying
	StateAvailable
)

func (s PieceState) String() string {
	switch s {
	case StateMissing:
		return "missing"
	case StateDownloading:
		return "downloading"
	case StateVerifying:
		return "verifying"
	case StateAvailable:
		return "available"
	default:
		return "???"
	}
}

type blockState struct {
	owner     peer.PeerId
	requested bool
	received  bool
}

type piece struct {
	index        int
	blocks       []blockState
	length       uint64
	free         uint64
	inflight     uint64
	missing      uint64
	priority     uint64
	availability uint64
}

// ordinamento naturale dei pezzi
// 1-numero di blocchi liberi
// 2-priorità pezzi
// 3-numero blocchi disponibili
// 4-indice blocco
func compare(a *piece, b *piece) int {
	return cmp.Or(
		cmp.Compare(a.free, b.free),
		cmp.Compare(a.priority, b.priority),
		cmp.Compare(a.availability, b.availability),
		cmp.Compare(a.index, b.index),
	)
}

func newPiece(index int, length uint64) *piece {
	p := &piece{
		index:  index,
		blocks: make([]blockState, (length+peer.BlockSize-1)/peer.BlockSize),
		length: length,
	}
	p.reset()
	return p
}

func (p *piece) request(i int) peer.BlockRequest {
	begin := uint64(i) * peer.BlockSize
	return peer.BlockRequest{
		Index:  uint32(p.index),
		Begin:  uint32(begin),
		Length: uint32(min(peer.BlockSize, p.length-begin)),
	}
}

func (p *piece) reserve(owner peer.PeerId, n int) []peer.BlockRequest {
	res := make([]peer.BlockRequest, 0)
	for i := range p.blocks {
		if len(res) == n {
			break
		}
		b := &p.blocks[i]
		if b.requested || b.received {
			continue
		}
		b.owner = owner
		b.requested = true
		p.free--
		p.inflight++
		res = append(res, p.request(i))
	}
	return res
}

// ritorna l'indice del blocco e se è attualmente richiesto da owner
func (p *piece) pending(owner peer.PeerId, req peer.BlockRequest) (int, bool) {
	i := int(req.Begin / peer.BlockSize)
	if i >= len(p.blocks) || p.request(i) != req {
		return 0, false
	}
	b := p.blocks[i]
	return i, b.requested && b.owner == owner && !b.received
}

func (p *piece) reset() {
	clear(p.blocks)
	p.free = uint64(len(p.blocks))
	p.missing = p.free
	p.inflight = 0
}

func (p *piece) releaseAll(owner peer.PeerId) {
	for i, b := range p.blocks {
		if b.requested && !b.received && b.owner == owner {
			p.release(i)
		}
	}
}

func (p *piece) release(i int) {
	p.blocks[i] = blockState{}
	p.inflight--
	p.free++
}
