package pool

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
	"github.com/ShawQQ/nellie/internal/session"
)

// fakeConn registra le scritture e legge da un buffer preparato
type fakeConn struct {
	net.Conn //i metodi non ridefiniti non vengono usati
	in       bytes.Buffer
	out      bytes.Buffer
}

func (c *fakeConn) Read(b []byte) (int, error)      { return c.in.Read(b) }
func (c *fakeConn) Write(b []byte) (int, error)     { return c.out.Write(b) }
func (c *fakeConn) SetReadDeadline(time.Time) error { return nil }
func (c *fakeConn) SetWriteDeadline(time.Time) error {
	return nil
}

// messaggi scritti dal worker dall'ultima chiamata
func (c *fakeConn) sent(t *testing.T) []*peer.Message {
	t.Helper()
	res := make([]*peer.Message, 0)
	for c.out.Len() > 0 {
		m, err := session.ReadMessage(&c.out)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		res = append(res, m)
	}
	return res
}

func newWorker(t *testing.T, f *fixture, conn net.Conn) *worker {
	t.Helper()
	p, err := NewPool(f.cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	remote := fakePeers(1)[0]
	remote.PeerId = peer.PeerId{1}
	return &worker{
		pool:     p,
		remote:   &remote,
		conn:     conn,
		abort:    func(error) {},
		choked:   true,
		inflight: make(map[peer.BlockRequest]bool),
		since:    time.Now(),
		lastSend: time.Now(),
	}
}

func bitfieldMessage(n int, pieces ...int) *peer.Message {
	b := peer.NewBitfield(n)
	for _, i := range pieces {
		b.SetPiece(i)
	}
	return peer.NewBitfieldMessage(b)
}

// worker registrato, unchoked e interessato. L'ultimo pezzo è escluso perché
// ha un solo blocco: così una pipeline di 2 corrisponde ad un pezzo intero
func readyWorker(t *testing.T, f *fixture) (*worker, *fakeConn) {
	t.Helper()
	conn := &fakeConn{}
	w := newWorker(t, f, conn)
	if err := w.register(bitfieldMessage(f.cfg.NumPieces, 0, 1, 2, 3)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w.choked, w.interested = false, true
	return w, conn
}

// richiede i blocchi e ritorna quelli in volo
func requestBlocks(t *testing.T, w *worker, conn *fakeConn) []peer.BlockRequest {
	t.Helper()
	if _, err := w.request(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := make([]peer.BlockRequest, 0)
	for _, m := range conn.sent(t) {
		r, err := m.ToRequest()
		if m.ID != peer.MsgRequest || err != nil {
			t.Fatalf("expected a request, got %s", m.ID)
		}
		res = append(res, *r)
	}
	return res
}

func (f *fixture) pieceMessage(r peer.BlockRequest) *peer.Message {
	start := int(r.Index)*testPieceLen + int(r.Begin)
	return peer.NewPieceMessage(&peer.Block{Index: r.Index, Begin: r.Begin, Data: f.content[start : start+int(r.Length)]})
}

func TestWorkerFirstMessage(t *testing.T) {
	conn := &fakeConn{}
	session.WriteMessage(&conn.in, peer.NewKeepAlive())
	session.WriteMessage(&conn.in, peer.NewUnchokeMessage())
	w := newWorker(t, newFixture(t), conn)

	m, err := w.firstMessage()
	if err != nil || m.KeepAlive || m.ID != peer.MsgUnchoke {
		t.Fatalf("firstMessage() = %+v, %v, want unchoke", m, err)
	}
}

func TestWorkerFirstMessageTimeout(t *testing.T) {
	f := newFixture(t)
	f.cfg.IdleTimeout = 30 * time.Millisecond
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()

	var pe *PoolError
	if _, err := newWorker(t, f, local).firstMessage(); !errors.As(err, &pe) {
		t.Fatalf("expected *PoolError, got %v", err)
	}
}

func TestWorkerRegister(t *testing.T) {
	tests := map[string]struct {
		first *peer.Message
		has   bool //il peer possiede il pezzo 1
	}{
		"bitfield": {first: bitfieldMessage(5, 1), has: true},
		"other":    {first: peer.NewUnchokeMessage()},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := newWorker(t, newFixture(t), &fakeConn{})
			if err := w.register(tt.first); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if w.remote.Bitfield.NumPieces != 5 || w.remote.Bitfield.HasPiece(1) != tt.has {
				t.Fatalf("unexpected bitfield: %+v", w.remote.Bitfield)
			}
			if _, _, err := w.pool.Config.Pieces.Next(w.remote.PeerId, 0); err != nil {
				t.Fatalf("peer not registered: %v", err)
			}
		})
	}
}

func TestWorkerRegisterWrongSize(t *testing.T) {
	w := newWorker(t, newFixture(t), &fakeConn{})
	if err := w.register(bitfieldMessage(20)); err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestWorkerHandleAvailability(t *testing.T) {
	w := newWorker(t, newFixture(t), &fakeConn{})
	if err := w.register(peer.NewUnchokeMessage()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, m := range []*peer.Message{peer.NewHaveMessage(2), bitfieldMessage(5, 4), peer.NewKeepAlive()} {
		if err := w.handle(m); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !w.remote.Bitfield.HasPiece(2) || !w.remote.Bitfield.HasPiece(4) {
		t.Fatalf("bitfield not updated: %+v", w.remote.Bitfield)
	}
	if err := w.handle(peer.NewHaveMessage(99)); err == nil {
		t.Fatal("out of range have: expected an error")
	}
}

func TestWorkerSendsInterested(t *testing.T) {
	conn := &fakeConn{}
	w := newWorker(t, newFixture(t), conn)
	if err := w.register(bitfieldMessage(5, 0)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for range 2 { //interested va inviato una sola volta
		if _, err := w.request(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	got := conn.sent(t)
	if len(got) != 1 || got[0].ID != peer.MsgInterested {
		t.Fatalf("got %d messages, want a single interested", len(got))
	}
}

func TestWorkerPipeline(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 3
	w, conn := readyWorker(t, f)

	w.choked = true
	if got := requestBlocks(t, w, conn); len(got) != 0 {
		t.Fatalf("choked worker requested %d blocks", len(got))
	}
	w.choked = false
	if got := requestBlocks(t, w, conn); len(got) != 3 || len(w.inflight) != 3 {
		t.Fatalf("got %d requests, %d in flight, want 3", len(got), len(w.inflight))
	}
	if got := requestBlocks(t, w, conn); len(got) != 0 {
		t.Fatalf("pipeline full but requested %d blocks", len(got))
	}
}

func TestWorkerChoke(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 2
	w, conn := readyWorker(t, f)
	before := requestBlocks(t, w, conn)

	if err := w.handle(peer.NewChokeMessage()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !w.choked || len(w.inflight) != 0 {
		t.Fatalf("choked %v, %d in flight", w.choked, len(w.inflight))
	}
	//un blocco arrivato dopo il choke viene ignorato
	if err := w.handle(f.pieceMessage(before[0])); err != nil {
		t.Fatalf("stale block: %v", err)
	}
	if err := w.handle(peer.NewUnchokeMessage()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	after := requestBlocks(t, w, conn)
	if len(after) != 2 || after[0] != before[0] || after[1] != before[1] {
		t.Fatalf("got %+v, want released blocks %+v", after, before)
	}
}

func TestWorkerReceivesPiece(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 2 //esattamente un pezzo
	w, conn := readyWorker(t, f)
	for _, r := range requestBlocks(t, w, conn) {
		if err := w.handle(f.pieceMessage(r)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if len(w.inflight) != 0 {
		t.Fatalf("%d blocks still in flight", len(w.inflight))
	}
	if !bytes.Equal(f.out.data[:testPieceLen], f.content[:testPieceLen]) {
		t.Fatal("piece not written")
	}
}

// riceve un pezzo alterato, ritorna il risultato dell'ultimo blocco
func corruptedPiece(t *testing.T, w *worker, conn *fakeConn) error {
	t.Helper()
	reqs := requestBlocks(t, w, conn)
	if len(reqs) != 2 {
		t.Fatalf("got %d requests, want 2", len(reqs))
	}
	var err error
	for _, r := range reqs {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		err = w.handle(peer.NewPieceMessage(&peer.Block{Index: r.Index, Begin: r.Begin, Data: make([]byte, r.Length)}))
	}
	return err
}

func TestWorkerCorruptedPieces(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 2
	w, conn := readyWorker(t, f)

	for i := 1; i < piece.MaxStrikes; i++ {
		if err := corruptedPiece(t, w, conn); err != nil {
			t.Fatalf("failure %d must be tolerated, got %v", i, err)
		}
	}
	var pe *PoolError
	if err := corruptedPiece(t, w, conn); !errors.As(err, &pe) {
		t.Fatalf("expected *PoolError after %d failures, got %v", piece.MaxStrikes, err)
	}
}

func TestWorkerStorageFailureAborts(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 2
	f.out.err = errors.New("disk full")
	w, conn := readyWorker(t, f)
	var cause error
	w.abort = func(err error) { cause = err }

	var err error
	for _, r := range requestBlocks(t, w, conn) {
		err = w.handle(f.pieceMessage(r))
	}
	var se *piece.PieceStorageError
	if !errors.As(err, &se) || !errors.As(cause, &se) {
		t.Fatalf("error %v, abort cause %v, want storage errors", err, cause)
	}
}

func TestWorkerCheck(t *testing.T) {
	tests := map[string]struct {
		setup     func(w *worker)
		wantErr   bool
		keepAlive bool
	}{
		"healthy":         {setup: func(*worker) {}},
		"request timeout": {setup: func(w *worker) { w.inflight[peer.BlockRequest{}] = true; w.since = time.Time{} }, wantErr: true},
		"idle and choked": {setup: func(w *worker) { w.since = time.Time{} }, wantErr: true},
		"keep alive":      {setup: func(w *worker) { w.lastSend = time.Time{} }, keepAlive: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			conn := &fakeConn{}
			w := newWorker(t, newFixture(t), conn)
			tt.setup(w)
			if err := w.check(); (err != nil) != tt.wantErr {
				t.Fatalf("check() = %v, wantErr %v", err, tt.wantErr)
			}
			got := conn.sent(t)
			if tt.keepAlive != (len(got) == 1 && got[0].KeepAlive) {
				t.Fatalf("unexpected messages: %d", len(got))
			}
		})
	}
}

// avvia run su una pipe: il lato remoto scrive con send e riceve su received
func startWorker(t *testing.T, f *fixture) (w *worker, send func(*peer.Message), received <-chan *peer.Message, stop func() error) {
	t.Helper()
	local, remote := net.Pipe()
	w = newWorker(t, f, local)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	result := make(chan error, 1)
	go func() {
		result <- w.run(ctx)
		local.Close()
	}()
	messages := make(chan *peer.Message, 64)
	go func() {
		for {
			m, err := session.ReadMessage(remote)
			if err != nil {
				return
			}
			messages <- m
		}
	}()
	var once sync.Once
	var err error
	//stop chiude il lato remoto e ritorna l'errore di run
	stop = func() error {
		once.Do(func() {
			remote.Close()
			err = <-result
			cancel()
		})
		return err
	}
	t.Cleanup(func() { stop() })
	send = func(m *peer.Message) {
		t.Helper()
		remote.SetWriteDeadline(time.Now().Add(time.Second))
		if err := session.WriteMessage(remote, m); err != nil {
			t.Fatalf("can't send %s: %v", m.ID, err)
		}
	}
	return w, send, messages, stop
}

func expect(t *testing.T, received <-chan *peer.Message, id peer.MessageID) {
	t.Helper()
	select {
	case m := <-received:
		if m.ID != id {
			t.Fatalf("got %s, want %s", m.ID, id)
		}
	case <-time.After(time.Second):
		t.Fatalf("no %s message received", id)
	}
}

// uscendo il worker deve togliere il peer dalla coda e liberare i suoi blocchi
func TestWorkerRunRemovesPeer(t *testing.T) {
	f := newFixture(t)
	w, send, received, stop := startWorker(t, f)
	send(bitfieldMessage(5, 0))
	//l'unchoke viene inviato comunque, così il test non dipende da interested
	send(peer.NewUnchokeMessage())
	select {
	case <-received:
	case <-time.After(time.Second):
	}
	if err := stop(); err == nil {
		t.Fatal("expected an error after disconnection")
	}
	if _, _, err := w.pool.Config.Pieces.Next(w.remote.PeerId, 1); err == nil {
		t.Fatal("peer still registered in the queue")
	}
}

// il primo messaggio, se non è un bitfield, non va perso
func TestWorkerRunHandlesFirstMessage(t *testing.T) {
	_, send, received, _ := startWorker(t, newFixture(t))
	send(peer.NewHaveMessage(0))
	expect(t, received, peer.MsgInterested)
}

// un worker deve uscire anche se il suo peer è stato escluso per pezzi
// completati da un altro worker
func TestWorkerStopsWhenPeerIsBanned(t *testing.T) {
	f := newFixture(t)
	f.cfg.Pipeline = 1
	first, conn := readyWorker(t, f)

	other := *first.remote
	other.PeerId = peer.PeerId{2}
	second := &worker{pool: first.pool, remote: &other, conn: &fakeConn{}, inflight: map[peer.BlockRequest]bool{}, interested: true}
	if err := second.register(bitfieldMessage(f.cfg.NumPieces, 0, 1, 2, 3)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for range piece.MaxStrikes {
		//first invia un blocco errato, second completa il pezzo
		for _, w := range []*worker{first, second} {
			c := w.conn.(*fakeConn)
			r := requestBlocks(t, w, c)[0]
			m := f.pieceMessage(r)
			if w == first {
				m = peer.NewPieceMessage(&peer.Block{Index: r.Index, Begin: r.Begin, Data: make([]byte, r.Length)})
			}
			err := w.handle(m)
			if err != nil && !first.pool.Config.Pieces.Banned(w.remote.PeerId) {
				t.Fatalf("unexpected error: %v", err)
			}
		}
	}
	var pe *PoolError
	if _, err := first.request(); !errors.As(err, &pe) {
		t.Fatalf("expected *PoolError, got %v (sent %d)", err, len(conn.sent(t)))
	}
}
