package piece

import (
	"cmp"

	"github.com/ShawQQ/nellie/internal/peer"
)

type blockState struct {
	owner     peer.PeerId
	requested bool
	received  bool
}

type piece struct {
	index        uint32
	blocks       []blockState
	lenght       uint64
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

func (p *piece) toBlockRequest(i int) peer.BlockRequest {
	begin := uint64(i * peer.BlockSize)
	return peer.BlockRequest{
		Index:  p.index,
		Begin:  uint32(begin),
		Lenght: uint32(min(peer.BlockSize, p.lenght-begin)),
	}
}

func (p *piece) releaseBlock(i int) {
	p.blocks[i] = blockState{}
	p.free++
	p.inflight--
}
