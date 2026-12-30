package piece

import (
	"testing"

	"github.com/ShawQQ/nellie/internal/peer"
)

func TestCompare(t *testing.T) {
	base := piece{index: 1, free: 2, priority: 2, availability: 2}
	tests := map[string]struct {
		other piece
		want  int
	}{
		"equal":              {other: base, want: 0},
		"fewer free blocks":  {other: piece{index: 9, free: 1, priority: 9, availability: 9}, want: 1},
		"lower priority":     {other: piece{index: 9, free: 2, priority: 1, availability: 9}, want: 1},
		"lower availability": {other: piece{index: 9, free: 2, priority: 2, availability: 1}, want: 1},
		"lower index":        {other: piece{index: 0, free: 2, priority: 2, availability: 2}, want: 1},
		"higher index":       {other: piece{index: 2, free: 2, priority: 2, availability: 2}, want: -1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := compare(&base, &tt.other); got != tt.want {
				t.Fatalf("compare() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestNewPieceBlocks(t *testing.T) {
	tests := map[string]struct {
		length uint64
		blocks []uint32 //lunghezza attesa di ogni blocco
	}{
		"exact blocks":     {length: 2 * peer.BlockSize, blocks: []uint32{peer.BlockSize, peer.BlockSize}},
		"short last block": {length: peer.BlockSize + 100, blocks: []uint32{peer.BlockSize, 100}},
		"less than block":  {length: 100, blocks: []uint32{100}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p := newPiece(3, tt.length)
			n := uint64(len(tt.blocks))
			if uint64(len(p.blocks)) != n || p.free != n || p.missing != n || p.inflight != 0 {
				t.Fatalf("blocks %d, free %d, missing %d, inflight %d, want %d blocks", len(p.blocks), p.free, p.missing, p.inflight, n)
			}
			for i, length := range tt.blocks {
				want := peer.BlockRequest{Index: 3, Begin: uint32(i) * peer.BlockSize, Length: length}
				if got := p.request(i); got != want {
					t.Errorf("request(%d) = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func checkCounters(t *testing.T, p *piece, free, inflight uint64) {
	t.Helper()
	if p.free != free || p.inflight != inflight {
		t.Fatalf("free %d, inflight %d, want %d, %d", p.free, p.inflight, free, inflight)
	}
}

func TestPieceReserve(t *testing.T) {
	p := newPiece(0, 4*peer.BlockSize)
	a, b := peer.PeerId{1}, peer.PeerId{2}

	if got := p.reserve(a, 0); len(got) != 0 {
		t.Fatalf("reserve(0) returned %d blocks", len(got))
	}
	first := p.reserve(a, 3)
	if len(first) != 3 {
		t.Fatalf("got %d blocks, want 3", len(first))
	}
	checkCounters(t, p, 1, 3)
	//solo il blocco rimasto può essere assegnato
	rest := p.reserve(b, 10)
	if len(rest) != 1 || rest[0].Begin != 3*peer.BlockSize {
		t.Fatalf("got %+v, want the last block", rest)
	}
	checkCounters(t, p, 0, 4)
}

func TestPiecePending(t *testing.T) {
	p := newPiece(0, 2*peer.BlockSize)
	owner := peer.PeerId{1}
	req := p.reserve(owner, 1)[0]

	tests := map[string]struct {
		owner peer.PeerId
		req   peer.BlockRequest
		want  bool
	}{
		"requested":     {owner: owner, req: req, want: true},
		"other owner":   {owner: peer.PeerId{2}, req: req},
		"wrong length":  {owner: owner, req: peer.BlockRequest{Begin: req.Begin, Length: 1}},
		"misaligned":    {owner: owner, req: peer.BlockRequest{Begin: 1, Length: req.Length}},
		"wrong piece":   {owner: owner, req: peer.BlockRequest{Index: 1, Length: req.Length}},
		"out of range":  {owner: owner, req: peer.BlockRequest{Begin: 8 * peer.BlockSize, Length: req.Length}},
		"never claimed": {owner: owner, req: p.request(1)},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, ok := p.pending(tt.owner, tt.req); ok != tt.want {
				t.Fatalf("pending() = %v, want %v", ok, tt.want)
			}
		})
	}

	p.blocks[0].received = true
	if _, ok := p.pending(owner, req); ok {
		t.Fatal("received block still pending")
	}
}

func TestPieceRelease(t *testing.T) {
	p := newPiece(0, 4*peer.BlockSize)
	a, b := peer.PeerId{1}, peer.PeerId{2}
	p.reserve(a, 2)
	p.reserve(b, 2)
	p.blocks[0].received = true //consegnato: non va liberato
	p.inflight--

	p.releaseAll(a)

	checkCounters(t, p, 1, 2)
	if !p.blocks[0].received || p.blocks[1] != (blockState{}) || p.blocks[2].owner != b {
		t.Fatalf("unexpected block states: %+v", p.blocks)
	}
	p.release(2)
	checkCounters(t, p, 2, 1)
}

func TestPieceReset(t *testing.T) {
	p := newPiece(0, 2*peer.BlockSize)
	p.priority, p.availability = 3, 4
	p.reserve(peer.PeerId{1}, 2)
	p.missing = 0

	p.reset()

	checkCounters(t, p, 2, 0)
	if p.missing != 2 || p.blocks[0] != (blockState{}) {
		t.Fatalf("missing %d, blocks %+v", p.missing, p.blocks)
	}
	if p.priority != 3 || p.availability != 4 {
		t.Fatalf("reset changed priority %d or availability %d", p.priority, p.availability)
	}
}
