package client

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/session"
	"github.com/ShawQQ/nellie/internal/torrent"
	"github.com/ShawQQ/nellie/internal/tracker"
)

const (
	testPieceLen = 2 * peer.BlockSize
	//tre pezzi, l'ultimo di un solo blocco
	testTotal   = 2*testPieceLen + peer.BlockSize
	testName    = "test.bin"
	failureBody = "d14:failure reason2:noe"
)

func testContent() []byte {
	content := make([]byte, testTotal)
	for i := range content {
		content[i] = byte(i % 251)
	}
	return content
}

// bencodeInfo costruisce l'info dict a file singolo di testContent
func bencodeInfo(name string) string {
	content := testContent()
	var hashes []byte
	for i := 0; i < len(content); i += testPieceLen {
		sum := sha1.Sum(content[i:min(i+testPieceLen, len(content))])
		hashes = append(hashes, sum[:]...)
	}
	return fmt.Sprintf("d6:lengthi%de4:name%d:%s12:piece lengthi%de6:pieces%d:%se",
		len(content), len(name), name, testPieceLen, len(hashes), hashes)
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.torrent")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("cannot write temp file: %v", err)
	}
	return p
}

// torrentFile scrive un .torrent con il tracker indicato e ne ritorna il path
func torrentFile(t *testing.T, announce, name string) string {
	t.Helper()
	return writeTemp(t, fmt.Sprintf("d8:announce%d:%s4:info%se", len(announce), announce, bencodeInfo(name)))
}

func testMetadata(t *testing.T, announce string) *torrent.TorrentMetadata {
	t.Helper()
	m, err := torrent.ParseFile(torrentFile(t, announce, testName))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return m
}

// client con attese brevi tra un tentativo e l'altro, chiuso a fine test
func newTestClient(t *testing.T) *Client {
	t.Helper()
	c := NewClient(ClientConfig{DownloadDir: t.TempDir()})
	c.retryMin, c.retryMax = 10*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { c.Close() })
	return c
}

// fakeTracker è un tracker HTTP che registra le richieste ricevute.
// Va creato prima del client, così alla fine del test viene chiuso per ultimo
type fakeTracker struct {
	url string

	mu       sync.Mutex
	requests []url.Values
	times    []time.Time
}

// respond riceve il numero della richiesta (da 0); se ritorna nil il tracker
// non risponde finché il client non abbandona la richiesta
func newFakeTracker(t *testing.T, respond func(n int) []byte) *fakeTracker {
	t.Helper()
	f := &fakeTracker{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		n := len(f.requests)
		f.requests = append(f.requests, r.URL.Query())
		f.times = append(f.times, time.Now())
		f.mu.Unlock()
		body := respond(n)
		if body == nil {
			<-r.Context().Done()
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL + "/announce"
	return f
}

func silent(int) []byte { return nil }

func always(body []byte) func(int) []byte {
	return func(int) []byte { return body }
}

func (f *fakeTracker) calls() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeTracker) events() []string {
	res := make([]string, 0)
	for _, q := range f.calls() {
		res = append(res, q.Get("event"))
	}
	return res
}

// tempo trascorso tra una richiesta e la successiva
func (f *fakeTracker) gaps() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	res := make([]time.Duration, 0)
	for i := 1; i < len(f.times); i++ {
		res = append(res, f.times[i].Sub(f.times[i-1]))
	}
	return res
}

// peersBody costruisce una risposta del tracker con i peer compact indicati
func peersBody(peers ...netip.AddrPort) []byte {
	var compact []byte
	for _, p := range peers {
		ip := p.Addr().As4()
		compact = append(compact, ip[:]...)
		compact = append(compact, byte(p.Port()>>8), byte(p.Port()))
	}
	return fmt.Appendf(nil, "d8:intervali1800e5:peers%d:%se", len(compact), compact)
}

type behavior int

const (
	honest  behavior = iota
	partial          //invia due blocchi e chiude la connessione
	stalled          //non risponde alle richieste
)

// seeder simulato con tutti i pezzi di testContent.
// requested viene chiuso alla prima richiesta di un blocco
func newSeeder(t *testing.T, infoHash [sha1.Size]byte, b behavior) (addr netip.AddrPort, requested <-chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("can't listen: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	first := make(chan struct{})
	onRequest := sync.OnceFunc(func() { close(first) })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serve(conn, infoHash, b, onRequest)
		}
	}()
	return netip.MustParseAddrPort(l.Addr().String()), first
}

func serve(conn net.Conn, infoHash [sha1.Size]byte, b behavior, onRequest func()) {
	defer conn.Close()
	if _, err := io.CopyN(io.Discard, conn, 68); err != nil {
		return
	}
	conn.Write(peer.NewHandshake(infoHash, peer.PeerId{1}).Create())

	content := testContent()
	n := (len(content)-1)/testPieceLen + 1
	has := peer.NewBitfield(n)
	for i := range n {
		has.SetPiece(i)
	}
	session.WriteMessage(conn, peer.NewBitfieldMessage(has))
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
			onRequest()
			if b == stalled {
				continue
			}
			if b == partial && sent == 2 {
				return
			}
			r, err := m.ToRequest()
			if err != nil {
				return
			}
			start := int(r.Index)*testPieceLen + int(r.Begin)
			data := content[start : start+int(r.Length)]
			session.WriteMessage(conn, peer.NewPieceMessage(&peer.Block{Index: r.Index, Begin: r.Begin, Data: data}))
			sent++
		}
	}
}

func isDone(t *Torrent) bool {
	select {
	case <-t.Done():
		return true
	default:
		return false
	}
}

func TestNewClient(t *testing.T) {
	cfg := ClientConfig{DownloadDir: "downloads", Protocol: ProtocolTCP}
	c := NewClient(cfg)
	defer c.Close()

	if c.Cfg != cfg {
		t.Errorf("Cfg = %+v, want %+v", c.Cfg, cfg)
	}
	if err := c.Local.Validate(); err != nil {
		t.Errorf("invalid local peer: %v", err)
	}
	if got := c.Local.String(); got != "127.0.0.1:6881" {
		t.Errorf("Local = %s, want 127.0.0.1:6881", got)
	}
	if c.Dialer == nil || c.Dialer.Timeout() != dialTimeout {
		t.Errorf("unexpected dialer: %+v", c.Dialer)
	}
	if c.Torrents == nil || len(c.Torrents) != 0 {
		t.Errorf("Torrents = %v, want empty map", c.Torrents)
	}
	if c.Closed || c.ctx.Err() != nil {
		t.Error("new client is already closed")
	}
	if c.retryMin != defaultRetryMin || c.retryMax != defaultRetryMax {
		t.Errorf("retry = %v/%v, want %v/%v", c.retryMin, c.retryMax, defaultRetryMin, defaultRetryMax)
	}
}

func TestNewPeerId(t *testing.T) {
	a, b := newPeerId(), newPeerId()
	for _, id := range []peer.PeerId{a, b} {
		if !strings.HasPrefix(string(id[:]), peerIdPrefix) {
			t.Errorf("id %q without prefix %q", id, peerIdPrefix)
		}
		//tutti i byte dopo il prefisso devono essere valorizzati
		if slices.Contains(id[:], 0) {
			t.Errorf("id %q contains empty bytes", id)
		}
	}
	if a == b {
		t.Fatalf("got the same id twice: %q", a)
	}
}

func TestNewDialer(t *testing.T) {
	tests := map[string]ClientProtocol{
		"tcp":          ProtocolTCP,
		"utp fallback": ProtocolUTP,
		"unknown":      ClientProtocol(99),
	}
	for name, protocol := range tests {
		t.Run(name, func(t *testing.T) {
			d, ok := newDialer(protocol).(*dialer.TCPDialer)
			if !ok {
				t.Fatalf("expected *dialer.TCPDialer, got %T", newDialer(protocol))
			}
			if d.Timeout() != dialTimeout {
				t.Fatalf("timeout = %v, want %v", d.Timeout(), dialTimeout)
			}
		})
	}
}

func TestClientAdd(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)

	tr, err := c.Add(torrentFile(t, ft.url, testName))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Torrents[tr.InfoHash] != tr || len(c.Torrents) != 1 {
		t.Fatalf("torrent not registered: %v", c.Torrents)
	}
	if want := sha1.Sum([]byte(bencodeInfo(testName))); tr.InfoHash != want {
		t.Errorf("InfoHash = %x, want %x", tr.InfoHash, want)
	}
	if tr.Client != c || tr.Cancel == nil {
		t.Errorf("torrent not bound to the client")
	}
	if s := tr.Stat(); s.Name != testName || s.Total != testTotal || s.State != StateDownloading {
		t.Errorf("unexpected stat: %+v", s)
	}
	info, err := os.Stat(filepath.Join(c.Cfg.DownloadDir, testName))
	if err != nil || info.Size() != testTotal {
		t.Errorf("file not allocated: %v", err)
	}
	if isDone(tr) {
		t.Error("torrent already done")
	}
}

func TestClientAddInvalid(t *testing.T) {
	const announce = "http://127.0.0.1:1/announce"
	tests := map[string]struct {
		path  func(t *testing.T) string
		setup func(t *testing.T, c *Client)
		check func(err error) bool
	}{
		"missing file": {
			path:  func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope.torrent") },
			check: func(err error) bool { return errors.Is(err, os.ErrNotExist) },
		},
		"not bencode": {
			path: func(t *testing.T) string { return writeTemp(t, "definitely not bencode") },
		},
		"invalid metadata": {
			path: func(t *testing.T) string { return torrentFile(t, announce, "..") },
			check: func(err error) bool {
				var me *torrent.MetadataError
				return errors.As(err, &me)
			},
		},
		"no tracker": {
			path: func(t *testing.T) string { return writeTemp(t, "d4:info"+bencodeInfo(testName)+"e") },
			check: func(err error) bool {
				var te *tracker.TrackerError
				return errors.As(err, &te)
			},
		},
		"download dir is a file": {
			path:  func(t *testing.T) string { return torrentFile(t, announce, testName) },
			setup: func(t *testing.T, c *Client) { c.Cfg.DownloadDir = writeTemp(t, "x") },
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newTestClient(t)
			if tt.setup != nil {
				tt.setup(t, c)
			}
			tr, err := c.Add(tt.path(t))
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if tt.check != nil && !tt.check(err) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
			if tr != nil || len(c.Torrents) != 0 {
				t.Fatalf("torrent registered after a failure: %v", c.Torrents)
			}
		})
	}
}

func TestClientAddDuplicate(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)
	path := torrentFile(t, ft.url, testName)

	first, err := c.Add(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := c.Add(path); !errors.Is(err, ErrClientDuplicateTorrent) {
		t.Fatalf("got %v, want %v", err, ErrClientDuplicateTorrent)
	}
	if c.Torrents[first.InfoHash] != first || len(c.Torrents) != 1 {
		t.Fatalf("original torrent replaced: %v", c.Torrents)
	}
}

func TestClientAddSameName(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)
	if _, err := c.Add(torrentFile(t, ft.url, testName)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, name := range []string{testName, strings.ToUpper(testName)} {
		// il flag private cambia l'info hash
		info := strings.TrimSuffix(bencodeInfo(name), "e") + "7:privatei1ee"
		path := writeTemp(t, fmt.Sprintf("d8:announce%d:%s4:info%se", len(ft.url), ft.url, info))
		if _, err := c.Add(path); !errors.Is(err, ErrClientDuplicateTorrent) {
			t.Fatalf("name %s: got %v, want %v", name, err, ErrClientDuplicateTorrent)
		}
	}
	if len(c.Torrents) != 1 {
		t.Fatalf("conflicting torrent added: %v", c.Torrents)
	}
}

func TestClientAddAfterRemove(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)
	path := torrentFile(t, ft.url, testName)

	first, err := c.Add(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for hash := range c.Torrents {
		if err := c.Remove(hash); err != nil {
			t.Fatalf("remove: %v", err)
		}
	}
	second, err := c.Add(path)
	if err != nil {
		t.Fatalf("add after remove: %v", err)
	}
	if first == second {
		t.Fatal("expected a new torrent")
	}
}

func TestClientAddClosed(t *testing.T) {
	c := newTestClient(t)
	c.Close()

	path := torrentFile(t, "http://127.0.0.1:1/announce", testName)
	if _, err := c.Add(path); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("got %v, want %v", err, ErrClientClosed)
	}
	if len(c.Torrents) != 0 {
		t.Fatalf("torrent added to a closed client: %v", c.Torrents)
	}
}

func TestClientRemove(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)
	path := torrentFile(t, ft.url, testName)
	tr, err := c.Add(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if err := c.Remove(tr.InfoHash); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !isDone(tr) {
		t.Fatal("Remove returned before the torrent was done")
	}
	if s := tr.Stat(); s.State != StateStopped || s.Err != nil {
		t.Errorf("unexpected stat: %+v", s)
	}
	if len(c.Torrents) != 0 {
		t.Errorf("torrent still registered: %v", c.Torrents)
	}
	//i file restano su disco
	if _, err := os.Stat(filepath.Join(c.Cfg.DownloadDir, testName)); err != nil {
		t.Errorf("file removed from disk: %v", err)
	}
	if _, err := c.Add(path); err != nil {
		t.Errorf("can't add the torrent again: %v", err)
	}
}

func TestClientRemoveUnknown(t *testing.T) {
	c := newTestClient(t)
	var ce *ClientError
	if err := c.Remove([sha1.Size]byte{1}); !errors.As(err, &ce) {
		t.Fatalf("expected *ClientError, got %v", err)
	}
}

func TestClientClose(t *testing.T) {
	ft := newFakeTracker(t, silent)
	c := newTestClient(t)
	torrents := make([]*Torrent, 0)
	for _, name := range []string{"a.bin", "b.bin"} {
		tr, err := c.Add(torrentFile(t, ft.url, name))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		torrents = append(torrents, tr)
	}

	for range 2 { //chiudere due volte non è un errore
		if err := c.Close(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !c.Closed {
		t.Error("client not marked as closed")
	}
	for _, tr := range torrents {
		if !isDone(tr) {
			t.Fatalf("torrent %s still running", tr.Name)
		}
		if s := tr.Stat(); s.State != StateStopped {
			t.Errorf("torrent %s: state %s, want %s", tr.Name, s.State, StateStopped)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var te *TorrentError
		if err := tr.Wait(ctx); !errors.As(err, &te) {
			t.Errorf("Wait() = %v, want *TorrentError", err)
		}
	}
}
