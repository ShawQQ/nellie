package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
)

var (
	infoHash = [20]byte{1, 2, 3}
	localID  = peer.PeerId{'L'}
	remoteID = peer.PeerId{'R'}
)

// fakeConn è una connessione deterministica con errori iniettabili.
type fakeConn struct {
	net.Conn // i metodi non ridefiniti non vengono usati

	in          *bytes.Reader
	out         bytes.Buffer
	writeErr    error
	deadlineErr error
	onDrained   func() // chiamata quando è stato letto l'ultimo byte

	mu        sync.Mutex // SetDeadline arriva anche da context.AfterFunc
	deadlines []time.Time
	closed    bool
}

func newConn(reply []byte) *fakeConn { return &fakeConn{in: bytes.NewReader(reply)} }

func (c *fakeConn) Read(b []byte) (int, error) {
	n, err := c.in.Read(b)
	if c.in.Len() == 0 && c.onDrained != nil {
		c.onDrained()
		c.onDrained = nil
	}
	return n, err
}

func (c *fakeConn) Write(b []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.out.Write(b)
}

func (c *fakeConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadlines = append(c.deadlines, t)
	return c.deadlineErr
}

func (c *fakeConn) Close() error {
	c.closed = true
	return nil
}

func (c *fakeConn) deadlineCalls() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.deadlines...)
}

type dialFunc func(context.Context, *peer.Peer) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, p *peer.Peer) (net.Conn, error) {
	return f(ctx, p)
}
func (f dialFunc) Timeout() time.Duration {
	return 0
}

func dialTo(c net.Conn) dialer.Dialer {
	return dialFunc(func(context.Context, *peer.Peer) (net.Conn, error) { return c, nil })
}

func validPeer() *peer.Peer {
	return &peer.Peer{IP: netip.MustParseAddr("192.0.2.1"), Port: 6881}
}

func config(d dialer.Dialer) HandshakeConfig {
	return HandshakeConfig{Dialer: d, Self: peer.NewHandshake(infoHash, localID)}
}

func reply() []byte { return peer.NewHandshake(infoHash, remoteID).Create() }

// assertFailed controlla lo stato finale di una macchina fallita.
func assertFailed(t *testing.T, m *HandshakeMachine, res *HandshakeResult, err error) {
	t.Helper()
	if err == nil || res != nil {
		t.Fatalf("atteso un errore, ottenuto res=%v err=%v", res, err)
	}
	if m.State != HandshakeFailed || m.Conn != nil {
		t.Fatalf("stato=%s conn=%v", m.State, m.Conn)
	}
}

func TestStates(t *testing.T) {
	tests := []struct {
		state    HandshakeState
		name     string
		terminal bool
	}{
		{HandshakeIdle, "idle", false},
		{HandshakeConnecting, "connecting", false},
		{HandshakeSending, "sending", false},
		{HandshakeReceiving, "receiving", false},
		{HandshakeVerifying, "verifying", false},
		{HandshakeCompleted, "completed", true},
		{HandshakeFailed, "failed", true},
		{HandshakeState(99), "unknown(99)", false},
	}
	for _, tt := range tests {
		if got := tt.state.String(); got != tt.name {
			t.Errorf("String() = %q, atteso %q", got, tt.name)
		}
		if got := tt.state.isTerminal(); got != tt.terminal {
			t.Errorf("%s: isTerminal() = %v", tt.name, got)
		}
	}
}

func TestStateError(t *testing.T) {
	err := NewHandshakeStateError(&HandshakeMachine{State: HandshakeSending}, "boom")
	if err.State != HandshakeSending || err.Error() != "handshake failed in state sending: boom" {
		t.Fatal(err)
	}
}

func TestInvalidState(t *testing.T) {
	m := &HandshakeMachine{State: HandshakeCompleted}
	if next, err := m.step(); next != HandshakeFailed || err == nil {
		t.Fatal(next, err)
	}
}

func TestDefaultTimeout(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{
		0: defaultTimeout, -time.Second: defaultTimeout, time.Second: time.Second,
	} {
		m := NewHandshakeMachine(context.Background(), validPeer(), HandshakeConfig{Timeout: in})
		if m.Cfg.Timeout != want || m.State != HandshakeIdle {
			t.Errorf("Timeout(%v) = %v", in, m.Cfg.Timeout)
		}
	}
}

func TestSuccess(t *testing.T) {
	remote := peer.NewHandshake(infoHash, remoteID)
	remote.Reserved[7] = 0x04
	conn := newConn(append(remote.Create(), 0xAA)) // un byte del messaggio successivo
	cfg := config(dialTo(conn))
	cfg.Timeout = time.Minute

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewHandshakeMachine(ctx, validPeer(), cfg)
	start := time.Now()
	res, err := m.Run()
	if err != nil {
		t.Fatal(err)
	}
	if m.State != HandshakeCompleted || res.Conn != conn || conn.closed {
		t.Fatalf("stato=%s chiusa=%v", m.State, conn.closed)
	}
	if *res.Remote != *remote {
		t.Fatalf("handshake remoto: %+v", res.Remote)
	}
	if !bytes.Equal(conn.out.Bytes(), cfg.Self.Create()) {
		t.Fatalf("inviato %x", conn.out.Bytes())
	}
	if conn.in.Len() != 1 {
		t.Fatal("l'handshake non deve consumare i byte successivi")
	}
	d := conn.deadlineCalls()
	if len(d) != 1 || d[0].Before(start.Add(time.Minute)) {
		t.Fatalf("deadline: %v", d)
	}

	// Dopo il successo, annullare il context non tocca più la connessione.
	cancel()
	time.Sleep(20 * time.Millisecond)
	if len(conn.deadlineCalls()) != 1 {
		t.Fatal("la callback è rimasta registrata")
	}

	// La macchina è monouso.
	var stateErr *HandshakeStateError
	if _, err := m.Run(); !errors.As(err, &stateErr) || stateErr.State != HandshakeCompleted {
		t.Fatal(err)
	}
}

func TestFailures(t *testing.T) {
	boom := errors.New("boom")
	mutate := func(i int) []byte {
		b := reply()
		b[i] ^= 0xFF
		return b
	}
	tests := []struct {
		name  string
		reply []byte
		setup func(*fakeConn, *HandshakeConfig, *peer.Peer)
		want  string // testo atteso nell'errore
		is    error  // errore atteso nella catena
	}{
		{name: "peer non valido", want: "invalid port",
			setup: func(_ *fakeConn, _ *HandshakeConfig, p *peer.Peer) { p.Port = 0 }},
		{name: "errore di connessione", is: boom,
			setup: func(_ *fakeConn, c *HandshakeConfig, _ *peer.Peer) {
				c.Dialer = dialFunc(func(context.Context, *peer.Peer) (net.Conn, error) { return nil, boom })
			}},
		{name: "errore deadline", is: boom,
			setup: func(f *fakeConn, _ *HandshakeConfig, _ *peer.Peer) { f.deadlineErr = boom }},
		{name: "errore di scrittura", is: boom,
			setup: func(f *fakeConn, _ *HandshakeConfig, _ *peer.Peer) { f.writeErr = boom }},
		{name: "nessuna risposta", want: "can't read connection"},
		{name: "lunghezza del protocollo errata", reply: mutate(0), want: "invalid bittorent handshake"},
		{name: "risposta troncata", reply: reply()[:40], want: "can't read handshake body"},
		{name: "stringa di protocollo errata", reply: mutate(1), want: "invalid protocol string"},
		{name: "info hash diverso", reply: mutate(28), want: "info hash"},
		{name: "connessione a se stessi", want: "self connection",
			reply: peer.NewHandshake(infoHash, localID).Create()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := newConn(tt.reply)
			cfg := config(dialTo(conn))
			remote := validPeer()
			if tt.setup != nil {
				tt.setup(conn, &cfg, remote)
			}
			m := NewHandshakeMachine(context.Background(), remote, cfg)
			res, err := m.Run()
			assertFailed(t, m, res, err)
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("errore %v, atteso %v", err, tt.is)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("errore %q, atteso %q", err, tt.want)
			}
			// Se è stata aperta una connessione, deve essere chiusa.
			if len(conn.deadlineCalls()) > 0 && !conn.closed {
				t.Error("connessione non chiusa")
			}
		})
	}
}

func TestMissingConfig(t *testing.T) {
	noDialer := config(nil)
	noSelf := config(dialTo(newConn(nil)))
	noSelf.Self = nil
	for name, cfg := range map[string]HandshakeConfig{"dialer": noDialer, "self": noSelf} {
		m := NewHandshakeMachine(context.Background(), validPeer(), cfg)
		var stateErr *HandshakeStateError
		if res, err := m.Run(); res != nil || !errors.As(err, &stateErr) {
			t.Errorf("senza %s: res=%v err=%v", name, res, err)
		}
	}
}

// silentPeer legge il nostro handshake e non risponde.
func silentPeer(t *testing.T) (conn net.Conn, received <-chan struct{}) {
	local, remote := net.Pipe()
	t.Cleanup(func() { local.Close(); remote.Close() })
	done := make(chan struct{})
	go func() {
		if _, err := io.ReadFull(remote, make([]byte, 68)); err == nil {
			close(done)
		}
	}()
	return local, done
}

func TestTimeout(t *testing.T) {
	conn, _ := silentPeer(t)
	cfg := config(dialTo(conn))
	cfg.Timeout = 50 * time.Millisecond
	m := NewHandshakeMachine(context.Background(), validPeer(), cfg)
	start := time.Now()
	res, err := m.Run()
	assertFailed(t, m, res, err)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout ignorato: %v", elapsed)
	}
}

func TestCancelWhileReading(t *testing.T) {
	conn, received := silentPeer(t)
	cfg := config(dialTo(conn))
	cfg.Timeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-received
		cancel()
	}()
	m := NewHandshakeMachine(ctx, validPeer(), cfg)
	start := time.Now()
	res, err := m.Run()
	assertFailed(t, m, res, err)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancellazione ignorata: %v", elapsed)
	}
}

// Il context viene annullato quando la risposta è già arrivata per intero.
func TestCancelAtCompletion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn := newConn(reply())
	conn.onDrained = cancel
	m := NewHandshakeMachine(ctx, validPeer(), config(dialTo(conn)))
	res, err := m.Run()
	assertFailed(t, m, res, err)
	if !errors.Is(err, context.Canceled) || !conn.closed {
		t.Fatal(err, conn.closed)
	}
}

// Regressione: un handshake fallito non deve lasciare callback sul context.
func TestCancelAfterFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	conn := newConn(nil)
	m := NewHandshakeMachine(ctx, validPeer(), config(dialTo(conn)))
	res, err := m.Run()
	assertFailed(t, m, res, err)
	cancel()
	time.Sleep(50 * time.Millisecond)
	if n := len(conn.deadlineCalls()); n != 1 {
		t.Fatalf("SetDeadline chiamata %d volte", n)
	}
}

// Integrazione con TCPDialer su localhost.
func TestTCP(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		if _, err := io.ReadFull(c, make([]byte, 68)); err == nil {
			c.Write(reply())
		}
	}()

	addr := l.Addr().(*net.TCPAddr).AddrPort()
	remote := &peer.Peer{IP: addr.Addr(), Port: addr.Port()}
	res, err := NewHandshakeMachine(context.Background(), remote,
		config(dialer.NewTCPDialer(time.Second))).Run()
	if err != nil {
		t.Fatal(err)
	}
	defer res.Conn.Close()
	if res.Remote.PeerId != remoteID {
		t.Fatal(res.Remote.PeerId)
	}
}
