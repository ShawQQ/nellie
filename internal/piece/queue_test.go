package piece

import (
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

const testPieceLen = 2 * peer.BlockSize

var (
	idA = peer.PeerId{1}
	idB = peer.PeerId{2}
)

func testMetadata(total uint64) *torrent.TorrentMetadata {
	return &torrent.TorrentMetadata{
		TotalSize: total,
		Info:      torrent.TorrentInfo{PieceLength: bencode.BencodeInt(testPieceLen)},
	}
}

func newQueue(t *testing.T, total uint64) *PieceQueue {
	t.Helper()
	q, err := NewPieceQueue(testMetadata(total))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return q
}

// peer valido che possiede i pezzi indicati, tutti se non specificati
func testPeer(q *PieceQueue, id peer.PeerId, pieces ...int) *peer.Peer {
	has := peer.NewBitfield(len(q.pieces))
	if len(pieces) == 0 {
		for i := range q.pieces {
			has.SetPiece(i)
		}
	}
	for _, i := range pieces {
		has.SetPiece(i)
	}
	return &peer.Peer{PeerId: id, IP: netip.MustParseAddr("192.0.2.1"), Port: 6881, Bitfield: *has}
}

func addPeer(t *testing.T, q *PieceQueue, id peer.PeerId, pieces ...int) {
	t.Helper()
	if err := q.AddPeer(testPeer(q, id, pieces...)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func acquire(t *testing.T, q *PieceQueue, id peer.PeerId, n int) []peer.BlockRequest {
	t.Helper()
	reqs, _, err := q.Acquire(id, n)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return reqs
}

func blockFor(r peer.BlockRequest) *peer.Block {
	return &peer.Block{Index: r.Index, Begin: r.Begin, Data: make([]byte, r.Lenght)}
}

func noStore(*peer.Block) error { return nil }

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestNewPieceQueueInvalid(t *testing.T) {
	tests := map[string]*torrent.TorrentMetadata{
		"nil metadata":      nil,
		"zero total size":   testMetadata(0),
		"zero piece length": {TotalSize: 1},
	}
	for name, m := range tests {
		t.Run(name, func(t *testing.T) {
			var pe *PieceError
			if _, err := NewPieceQueue(m); !errors.As(err, &pe) {
				t.Fatalf("expected *PieceError, got %v", err)
			}
		})
	}
}

// la coda deve richiedere esattamente tutti i byte del torrent
func TestQueueCoversWholeTorrent(t *testing.T) {
	tests := map[string]struct {
		total  uint64
		pieces int
	}{
		"exact multiple":   {total: 3 * testPieceLen, pieces: 3},
		"short last block": {total: 2*testPieceLen + peer.BlockSize + 100, pieces: 3},
		"tiny last piece":  {total: testPieceLen + 100, pieces: 2},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			q := newQueue(t, tt.total)
			if len(q.pieces) != tt.pieces {
				t.Errorf("got %d pieces, want %d", len(q.pieces), tt.pieces)
			}
			addPeer(t, q, idA)
			var sum uint64
			for _, r := range acquire(t, q, idA, 100) {
				sum += uint64(r.Lenght)
			}
			if sum != tt.total {
				t.Errorf("requested %d byte, want %d", sum, tt.total)
			}
		})
	}
}

func TestAddPeer(t *testing.T) {
	q := newQueue(t, 2*testPieceLen+100)
	var pe *PieceError
	if err := q.AddPeer(nil); !errors.As(err, &pe) {
		t.Fatalf("nil peer: got %v", err)
	}
	if err := q.AddPeer(&peer.Peer{PeerId: idA}); !errors.As(err, &pe) {
		t.Fatalf("invalid peer: got %v", err)
	}

	p := testPeer(q, idA, 0)
	if err := q.AddPeer(p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := q.AddPeer(p); !errors.As(err, &pe) {
		t.Fatalf("duplicate peer: got %v", err)
	}
	if q.pieces[0].availability != 1 || q.pieces[1].availability != 0 {
		t.Fatalf("availability %d, %d, want 1, 0", q.pieces[0].availability, q.pieces[1].availability)
	}
	//la coda lavora su una copia del bitfield
	if err := q.Have(idA, 1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Bitfield.HasPiece(1) {
		t.Fatal("queue modified the caller's bitfield")
	}
}

func TestHave(t *testing.T) {
	q := newQueue(t, 2*testPieceLen+100)
	addPeer(t, q, idA, 0)
	if err := q.Have(idB, 1); err == nil {
		t.Fatal("unknown peer: expected an error")
	}
	if err := q.Have(idA, 99); err == nil {
		t.Fatal("out of range: expected an error")
	}

	_, wait, _ := q.Acquire(idA, 0)
	for range 2 { //il secondo have non deve contare
		if err := q.Have(idA, 1); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if q.pieces[1].availability != 1 {
		t.Fatalf("availability = %d, want 1", q.pieces[1].availability)
	}
	if !closed(wait) {
		t.Fatal("waiting workers not notified")
	}
}

func TestRemovePeer(t *testing.T) {
	q := newQueue(t, testPieceLen)
	addPeer(t, q, idA, 0)
	addPeer(t, q, idB, 0)
	acquire(t, q, idA, 10)
	_, wait, _ := q.Acquire(idB, 1)

	q.RemovePeer(idA)
	q.RemovePeer(idA) //peer sconosciuto: nessun effetto

	if q.pieces[0].availability != 1 {
		t.Fatalf("availability = %d, want 1", q.pieces[0].availability)
	}
	if !closed(wait) {
		t.Fatal("waiting workers not notified")
	}
	if got := acquire(t, q, idB, 10); len(got) != 2 {
		t.Fatalf("got %d blocks, want the 2 released", len(got))
	}
	if _, _, err := q.Acquire(idA, 1); err == nil {
		t.Fatal("removed peer can still acquire")
	}
}

func TestInteresting(t *testing.T) {
	q := newQueue(t, peer.BlockSize)
	if q.Interesting(idA) {
		t.Fatal("unknown peer is not interesting")
	}
	addPeer(t, q, idA)
	if !q.Interesting(idA) {
		t.Fatal("peer with a missing piece should be interesting")
	}
	req := acquire(t, q, idA, 1)[0]
	if _, err := q.Receive(idA, blockFor(req), noStore); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := q.Complete(0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q.Interesting(idA) {
		t.Fatal("peer with only completed pieces is not interesting")
	}
}

func TestAcquireOrder(t *testing.T) {
	q := newQueue(t, 3*testPieceLen+100)
	addPeer(t, q, idA, 0, 1, 2)
	addPeer(t, q, idB, 0, 1)

	steps := []struct {
		name string
		want uint32
	}{
		{name: "rarest", want: 2},
		{name: "partial piece first", want: 2},
	}
	for _, s := range steps {
		if got := acquire(t, q, idA, 1)[0].Index; got != s.want {
			t.Fatalf("%s: got piece %d, want %d", s.name, got, s.want)
		}
	}
	if err := q.SetPriority(0, 1); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := acquire(t, q, idA, 1)[0].Index; got != 1 {
		t.Fatalf("priority: got piece %d, want 1", got)
	}
	if err := q.SetPriority(99, 1); err == nil {
		t.Fatal("out of range: expected an error")
	}
}

func TestAcquireOnlyOwnedPieces(t *testing.T) {
	q := newQueue(t, 3*testPieceLen+100)
	addPeer(t, q, idA, 1)
	reqs := acquire(t, q, idA, 10)
	if len(reqs) != 2 || reqs[0].Index != 1 || reqs[1].Index != 1 {
		t.Fatalf("got %+v, want the 2 blocks of piece 1", reqs)
	}
	got, wait, err := q.Acquire(idA, 1)
	if err != nil || len(got) != 0 || wait == nil || closed(wait) {
		t.Fatalf("got %+v, %v, want no blocks and an open wait channel", got, err)
	}
}

func TestReceiveRejects(t *testing.T) {
	q := newQueue(t, testPieceLen)
	addPeer(t, q, idA)
	addPeer(t, q, idB)
	req := acquire(t, q, idA, 1)[0]

	tests := map[string]struct {
		id    peer.PeerId
		block *peer.Block
	}{
		"nil block":     {id: idA},
		"other peer":    {id: idB, block: blockFor(req)},
		"wrong length":  {id: idA, block: &peer.Block{Data: make([]byte, 1)}},
		"out of range":  {id: idA, block: &peer.Block{Index: 1 << 31, Data: make([]byte, req.Lenght)}},
		"not requested": {id: idA, block: &peer.Block{Begin: peer.BlockSize, Data: make([]byte, peer.BlockSize)}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			stored := false
			_, err := q.Receive(tt.id, tt.block, func(*peer.Block) error { stored = true; return nil })
			var pe *PieceError
			if !errors.As(err, &pe) || stored {
				t.Fatalf("got %v, stored %v, want *PieceError without storing", err, stored)
			}
		})
	}
	if _, err := q.Receive(idA, blockFor(req), nil); err == nil {
		t.Fatal("nil store: expected an error")
	}
}

func TestReceive(t *testing.T) {
	q := newQueue(t, testPieceLen)
	addPeer(t, q, idA)
	reqs := acquire(t, q, idA, 2)

	fail := errors.New("disk full")
	_, err := q.Receive(idA, blockFor(reqs[0]), func(*peer.Block) error { return fail })
	if !errors.Is(err, fail) {
		t.Fatalf("got %v, want %v", err, fail)
	}
	//il blocco non salvato torna disponibile
	if got := acquire(t, q, idA, 1); len(got) != 1 || got[0] != reqs[0] {
		t.Fatalf("got %+v, want %+v", got, reqs[0])
	}
	for i, r := range reqs {
		full, err := q.Receive(idA, blockFor(r), noStore)
		if err != nil || full != (i == 1) {
			t.Fatalf("Receive() = %v, %v at block %d", full, err, i)
		}
	}
	if _, err := q.Receive(idA, blockFor(reqs[0]), noStore); !errors.Is(err, ErrNotRequested) {
		t.Fatalf("duplicate block: got %v, want ErrNotRequested", err)
	}
}

func TestRelease(t *testing.T) {
	releases := map[string]func(q *PieceQueue, r peer.BlockRequest){
		"single": func(q *PieceQueue, r peer.BlockRequest) { q.Release(idA, r) },
		"all":    func(q *PieceQueue, _ peer.BlockRequest) { q.ReleaseAll(idA) },
	}
	for name, release := range releases {
		t.Run(name, func(t *testing.T) {
			q := newQueue(t, peer.BlockSize)
			addPeer(t, q, idA)
			addPeer(t, q, idB)
			req := acquire(t, q, idA, 1)[0]
			_, wait, _ := q.Acquire(idB, 1)

			release(q, req)

			if !closed(wait) {
				t.Fatal("waiting workers not notified")
			}
			if got := acquire(t, q, idB, 1); len(got) != 1 || got[0] != req {
				t.Fatalf("got %+v, want %+v", got, req)
			}
		})
	}
}

func TestCompleteAndReset(t *testing.T) {
	q := newQueue(t, peer.BlockSize)
	addPeer(t, q, idA)
	for _, verify := range []func(uint32) error{q.Complete, q.Reset} {
		if err := verify(0); err == nil {
			t.Fatal("piece not fully received: expected an error")
		}
		if err := verify(99); err == nil {
			t.Fatal("out of range: expected an error")
		}
	}

	for _, verify := range []func(uint32) error{q.Reset, q.Complete} {
		req := acquire(t, q, idA, 1)[0]
		if full, err := q.Receive(idA, blockFor(req), noStore); err != nil || !full {
			t.Fatalf("Receive() = %v, %v, want true, nil", full, err)
		}
		if err := verify(0); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !closed(q.Done()) {
		t.Fatal("done channel not closed")
	}
	if err := q.Complete(0); err == nil {
		t.Fatal("completed twice: expected an error")
	}
	if _, _, err := q.Acquire(idA, 1); !errors.Is(err, ErrCompleted) {
		t.Fatalf("got %v, want ErrCompleted", err)
	}
}

// da eseguire con -race
func TestQueueConcurrent(t *testing.T) {
	const workers = 8
	q := newQueue(t, 64*testPieceLen-100)
	timeout := time.After(5 * time.Second)
	var wg sync.WaitGroup
	for w := range workers {
		id := peer.PeerId{byte(w + 1)}
		addPeer(t, q, id)
		wg.Go(func() {
			for {
				reqs, wait, err := q.Acquire(id, 5)
				if errors.Is(err, ErrCompleted) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				if len(reqs) == 0 {
					select {
					case <-wait:
						continue
					case <-q.Done():
						return
					case <-timeout:
						t.Error("queue never completed")
						return
					}
				}
				for _, r := range reqs {
					full, err := q.Receive(id, blockFor(r), noStore)
					if err != nil {
						t.Error(err)
						return
					}
					if full {
						if err := q.Complete(r.Index); err != nil {
							t.Error(err)
							return
						}
					}
				}
			}
		})
	}
	wg.Wait()
}
