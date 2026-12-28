package pool

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
	"github.com/ShawQQ/nellie/internal/session"
	"github.com/ShawQQ/nellie/internal/torrent"
)

const (
	testPieceLen = 2 * peer.BlockSize
	//non multiplo di testPieceLen e con ultimo pezzo di blocchi interi
	testTotal = 4*testPieceLen + peer.BlockSize
)

var infoHash = [sha1.Size]byte{42}

type memoryWriter struct {
	mu   sync.Mutex
	data []byte
	err  error
}

func (m *memoryWriter) WriteAt(b []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return 0, m.err
	}
	return copy(m.data[off:], b), nil
}

type dialFunc func(context.Context, *peer.Peer) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, p *peer.Peer) (net.Conn, error) {
	return f(ctx, p)
}
func (f dialFunc) Timeout() time.Duration {
	return 0
}

type fixture struct {
	content []byte
	out     *memoryWriter
	cfg     PoolConfig
}

// configurazione con coda e storage reali, il dialer di default fallisce sempre
func newFixture(t *testing.T) *fixture {
	t.Helper()
	content := make([]byte, testTotal)
	for i := range content {
		content[i] = byte(i % 251)
	}
	var hashes []byte
	for i := 0; i < len(content); i += testPieceLen {
		sum := sha1.Sum(content[i:min(i+testPieceLen, len(content))])
		hashes = append(hashes, sum[:]...)
	}
	m := &torrent.TorrentMetadata{
		InfoHash:  infoHash,
		TotalSize: testTotal,
		Info:      torrent.TorrentInfo{PieceLength: testPieceLen, Pieces: bencode.BencodeString(hashes)},
	}
	queue, err := piece.NewPieceQueue(m)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := &memoryWriter{data: make([]byte, testTotal)}
	storage, err := piece.NewPieceStorage(m, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var d dialer.Dialer = dialFunc(func(context.Context, *peer.Peer) (net.Conn, error) {
		return nil, errors.New("unreachable")
	})
	return &fixture{content: content, out: out, cfg: PoolConfig{
		Queue:          queue,
		Storage:        storage,
		Dialer:         &d,
		Handshake:      peer.NewHandshake(infoHash, peer.PeerId{99}),
		NumPieces:      len(hashes) / sha1.Size,
		RequestTimeout: 500 * time.Millisecond,
		IdleTimeout:    500 * time.Millisecond,
	}}
}

func (f *fixture) run(t *testing.T, peers []peer.Peer) error {
	t.Helper()
	p, err := NewPool(f.cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.Run(ctx, peers)
}

func fakePeers(n int) []peer.Peer {
	peers := make([]peer.Peer, n)
	for i := range peers {
		peers[i] = peer.Peer{IP: netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)}), Port: 6881}
	}
	return peers
}

type behavior int

const (
	honest         behavior = iota
	haveOnly                //annuncia i pezzi con have, senza bitfield
	corrupt                 //invia sempre dati alterati
	corruptOnce             //altera solo il primo blocco
	closeOnRequest          //chiude la connessione alla prima richiesta
)

// seeder simulato: ogni peer ha il comportamento corrispondente alla sua posizione
func (f *fixture) seeders(t *testing.T, behaviors ...behavior) []peer.Peer {
	t.Helper()
	peers := fakePeers(len(behaviors))
	addresses := make(map[string]string)
	for i, b := range behaviors {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("can't listen: %v", err)
		}
		t.Cleanup(func() { l.Close() })
		addresses[peers[i].String()] = l.Addr().String()
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go f.serve(conn, peer.PeerId{byte(i + 1)}, b)
			}
		}()
	}
	var d dialer.Dialer = dialFunc(func(ctx context.Context, p *peer.Peer) (net.Conn, error) {
		var nd net.Dialer
		return nd.DialContext(ctx, "tcp", addresses[p.String()])
	})
	f.cfg.Dialer = &d
	return peers
}

func (f *fixture) serve(conn net.Conn, id peer.PeerId, b behavior) {
	defer conn.Close()
	if _, err := io.CopyN(io.Discard, conn, 68); err != nil {
		return
	}
	conn.Write(peer.NewHandshake(infoHash, id).Create())

	n := f.cfg.NumPieces
	has := peer.NewBitfield(n)
	for i := range n {
		has.SetPiece(i)
		if b == haveOnly {
			session.WriteMessage(conn, peer.NewHaveMessage(uint32(i)))
		}
	}
	if b != haveOnly {
		session.WriteMessage(conn, peer.NewBitfieldMessage(has))
	}
	sent := 0
	for {
		m, err := session.ReadMessage(conn)
		if err != nil {
			return
		}
		switch {
		case m.ID == peer.MsgInterested:
			session.WriteMessage(conn, peer.NewUnchokeMessage())
		case m.ID == peer.MsgRequest && !m.KeepAlive:
			if b == closeOnRequest {
				return
			}
			r, err := m.ToRequest()
			if err != nil {
				return
			}
			start := int(r.Index)*testPieceLen + int(r.Begin)
			data := bytes.Clone(f.content[start : start+int(r.Lenght)])
			if b == corrupt || b == corruptOnce && sent == 0 {
				data[0]++
			}
			sent++
			session.WriteMessage(conn, peer.NewPieceMessage(&peer.Block{Index: r.Index, Begin: r.Begin, Data: data}))
		}
	}
}

func TestNewPoolInvalid(t *testing.T) {
	tests := map[string]func(*PoolConfig){
		"no queue":     func(c *PoolConfig) { c.Queue = nil },
		"no storage":   func(c *PoolConfig) { c.Storage = nil },
		"no dialer":    func(c *PoolConfig) { c.Dialer = nil },
		"no handshake": func(c *PoolConfig) { c.Handshake = nil },
		"no pieces":    func(c *PoolConfig) { c.NumPieces = 0 },
	}
	for name, breakConfig := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := newFixture(t).cfg
			breakConfig(&cfg)
			var pe *PoolError
			if _, err := NewPool(cfg); !errors.As(err, &pe) {
				t.Fatalf("expected *PoolError, got %v", err)
			}
		})
	}
}

func TestNewPoolDefaults(t *testing.T) {
	cfg := newFixture(t).cfg
	cfg.RequestTimeout, cfg.IdleTimeout = 0, 0
	p, err := NewPool(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := p.Config
	if got.MaxPeers != defaultMaxPeers || got.Pipeline != defaultPipeline ||
		got.RequestTimeout != defaultRequestTimeout || got.IdleTimeout != defaultIdleTimeout {
		t.Fatalf("defaults not applied: %+v", got)
	}
}

func TestPoolNoUsablePeers(t *testing.T) {
	for name, peers := range map[string][]peer.Peer{"no peers": nil, "unreachable": fakePeers(3)} {
		t.Run(name, func(t *testing.T) {
			var pe *PoolError
			if err := newFixture(t).run(t, peers); !errors.As(err, &pe) {
				t.Fatalf("expected *PoolError, got %v", err)
			}
		})
	}
}

// conta le chiamate al dialer e quante sono contemporanee
func countingDialer(cfg *PoolConfig) (total, peak *int) {
	var mu sync.Mutex
	var active int
	total, peak = new(int), new(int)
	var d dialer.Dialer = dialFunc(func(context.Context, *peer.Peer) (net.Conn, error) {
		mu.Lock()
		*total++
		active++
		*peak = max(*peak, active)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		return nil, errors.New("unreachable")
	})
	cfg.Dialer = &d
	return total, peak
}

func TestPoolMaxPeers(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxPeers = 2
	total, peak := countingDialer(&f.cfg)
	f.run(t, fakePeers(6))
	if *total != 6 || *peak != 2 {
		t.Fatalf("dialed %d times with peak %d, want 6 and 2", *total, *peak)
	}
}

func TestPoolSkipsDuplicatePeers(t *testing.T) {
	f := newFixture(t)
	total, _ := countingDialer(&f.cfg)
	p := fakePeers(1)[0]
	f.run(t, []peer.Peer{p, p, p})
	if *total != 1 {
		t.Fatalf("dialed %d times, want 1", *total)
	}
}

func TestPoolCancel(t *testing.T) {
	f := newFixture(t)
	var d dialer.Dialer = dialFunc(func(ctx context.Context, _ *peer.Peer) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	f.cfg.Dialer = &d
	f.cfg.MaxPeers = 1
	p, err := NewPool(f.cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := p.Run(ctx, fakePeers(3)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
}

func TestPoolDownload(t *testing.T) {
	tests := map[string]struct {
		peers    []behavior
		maxPeers int
	}{
		"single seeder":             {peers: []behavior{honest}},
		"many seeders":              {peers: []behavior{honest, honest, honest}},
		"have messages only":        {peers: []behavior{haveOnly}},
		"one corrupted block":       {peers: []behavior{corruptOnce}},
		"corrupted then honest":     {peers: []behavior{corrupt, honest}, maxPeers: 1},
		"disconnected then honest":  {peers: []behavior{closeOnRequest, honest}, maxPeers: 1},
		"disconnected among honest": {peers: []behavior{closeOnRequest, honest}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			peers := f.seeders(t, tt.peers...)
			f.cfg.MaxPeers = tt.maxPeers
			if err := f.run(t, peers); err != nil {
				t.Fatalf("Run() = %v", err)
			}
			if !bytes.Equal(f.out.data, f.content) {
				t.Fatal("downloaded content differs")
			}
		})
	}
}

func TestPoolStorageFailure(t *testing.T) {
	f := newFixture(t)
	peers := f.seeders(t, honest)
	f.out.err = errors.New("disk full")
	var se *piece.PieceStorageError
	if err := f.run(t, peers); !errors.As(err, &se) {
		t.Fatalf("expected *piece.PieceStorageError, got %v", err)
	}
}
