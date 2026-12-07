package tracker

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	ip "github.com/ShawQQ/nellie/internal/net"
)

const testConnID uint64 = 0x1122334455667788

// ---------- helper: pacchetti ----------

func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// tid ritorna il transaction id di un pacchetto di richiesta (offset 12).
func tid(pkt []byte) uint32 { return be32(pkt[12:16]) }

func connectReply(tid uint32, connID uint64) []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint32(b[0:4], udpActionConnect)
	binary.BigEndian.PutUint32(b[4:8], tid)
	binary.BigEndian.PutUint64(b[8:16], connID)
	return b
}

func announceReply(tid uint32, interval, leechers, seeders int32, peers []byte) []byte {
	b := make([]byte, udpAnnounceHeaderSize, udpAnnounceHeaderSize+len(peers))
	binary.BigEndian.PutUint32(b[0:4], udpActionAnnounce)
	binary.BigEndian.PutUint32(b[4:8], tid)
	binary.BigEndian.PutUint32(b[8:12], uint32(interval))
	binary.BigEndian.PutUint32(b[12:16], uint32(leechers))
	binary.BigEndian.PutUint32(b[16:20], uint32(seeders))
	return append(b, peers...)
}

func errorReply(tid uint32, msg string) []byte {
	b := make([]byte, udpErrorHeaderSize)
	binary.BigEndian.PutUint32(b[0:4], udpActionError)
	binary.BigEndian.PutUint32(b[4:8], tid)
	return append(b, msg...)
}

// setAction ritorna una copia di b con l'action sostituita.
func setAction(b []byte, action uint32) []byte {
	out := slices.Clone(b)
	binary.BigEndian.PutUint32(out[0:4], action)
	return out
}

// ---------- helper: finto tracker UDP ----------

// step legge un pacchetto del client e ritorna i pacchetti con cui rispondere.
type step func(pkt []byte) [][]byte

func connectOK(pkt []byte) [][]byte { return [][]byte{connectReply(tid(pkt), testConnID)} }

// drop ignora il pacchetto: simula una perdita di rete.
func drop(pkt []byte) [][]byte { return nil }

func announceOK(peers []byte) step {
	return func(pkt []byte) [][]byte { return [][]byte{announceReply(tid(pkt), 1800, 3, 7, peers)} }
}

// reply risponde con un singolo pacchetto costruito dal transaction id ricevuto.
func reply(build func(tid uint32) []byte) step {
	return func(pkt []byte) [][]byte { return [][]byte{build(tid(pkt))} }
}

// serve esegue gli step in ordine, uno per ogni pacchetto ricevuto.
func serve(steps ...step) func(conn net.PacketConn) {
	return func(conn net.PacketConn) {
		for _, s := range steps {
			buf := make([]byte, 2048)
			n, addr, err := conn.ReadFrom(buf)
			if err != nil || n < 16 {
				return
			}
			for _, out := range s(buf[:n]) {
				conn.WriteTo(out, addr)
			}
		}
	}
}

// silent legge e scarta tutto finché il socket non viene chiuso.
func silent(conn net.PacketConn) {
	buf := make([]byte, 2048)
	for {
		if _, _, err := conn.ReadFrom(buf); err != nil {
			return
		}
	}
}

// newFakeUDPTracker avvia script in una goroutine e ritorna l'announce URL.
func newFakeUDPTracker(t *testing.T, script func(conn net.PacketConn)) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go script(conn)
	return "udp://" + conn.LocalAddr().String() + "/announce"
}

// announceSafe intercetta i panic di Announce e li trasforma in fallimenti.
func announceSafe(t *testing.T, tr Tracker, ctx context.Context, req *TrackerRequest) (resp *AnnounceResponse, err error) {
	t.Helper()
	if p := recovered(func() { resp, err = tr.Announce(ctx, req) }); p != nil {
		t.Fatalf("Announce panicked: %v", p)
	}
	return resp, err
}

// ---------- costruttori e validazione ----------

func TestValidUDPAnnounce(t *testing.T) {
	tests := []struct {
		name     string
		announce string
		wantErr  bool
	}{
		// --- casi validi ---
		{name: "hostname with path", announce: "udp://tracker.example.com:6969/announce"},
		{name: "ipv4 without path", announce: "udp://127.0.0.1:80"},
		{name: "ipv6", announce: "udp://[::1]:6969/announce"},

		// --- non validi ---
		{name: "http scheme", announce: "http://tracker.example.com:6969", wantErr: true},
		{name: "no port", announce: "udp://tracker.example.com", wantErr: true},
		{name: "port zero", announce: "udp://tracker.example.com:0", wantErr: true},
		{name: "port above 65535", announce: "udp://tracker.example.com:70000", wantErr: true},
		{name: "no host", announce: "udp://:6969", wantErr: true},
		{name: "malformed url", announce: "://bad", wantErr: true},
		{name: "empty", announce: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validUDPAnnounce(tt.announce)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var te *TrackerError
				if !errors.As(err, &te) {
					t.Fatalf("expected *TrackerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestNewUDPTracker(t *testing.T) {
	tr, err := NewUDPTracker("udp://tracker.example.com:6969/announce", 3*time.Second, 4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u := tr.(*UDPTracker)
	if u.Timeout != 3*time.Second || u.Retries != 4 || u.AnnounceURL.Host != "tracker.example.com:6969" {
		t.Fatalf("unexpected tracker: %+v", u)
	}

	if _, err := NewUDPTracker("http://tracker.example.com:6969", time.Second, 1); err == nil {
		t.Fatal("expected an error for a non-udp scheme, got nil")
	}
}

func TestNewUDPTrackerFromURL(t *testing.T) {
	tr, err := NewUDPTrackerFromURL("udp://tracker.example.com:6969/announce")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	u := tr.(*UDPTracker)
	if u.Timeout != defaultUDPTimeout || u.Retries != maxUDPRetries {
		t.Fatalf("timeout/retries = %v/%d, want %v/%d", u.Timeout, u.Retries, defaultUDPTimeout, maxUDPRetries)
	}
}

func TestValidUDPSize(t *testing.T) {
	over := uint64(math.MaxInt64) + 1

	tests := []struct {
		name    string
		mutate  func(r *TrackerRequest)
		wantErr bool
	}{
		{name: "small values"},
		{name: "max int64 is accepted", mutate: func(r *TrackerRequest) {
			r.Uploaded, r.Downloaded, r.Left = math.MaxInt64, math.MaxInt64, math.MaxInt64
		}},
		{name: "uploaded overflow", mutate: func(r *TrackerRequest) { r.Uploaded = over }, wantErr: true},
		{name: "downloaded overflow", mutate: func(r *TrackerRequest) { r.Downloaded = over }, wantErr: true},
		{name: "left overflow", mutate: func(r *TrackerRequest) { r.Left = over }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			if tt.mutate != nil {
				tt.mutate(req)
			}
			err := validUDPSize(req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validUDPSize() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestOpenSocketFamily(t *testing.T) {
	tests := []struct {
		name       string
		announce   string
		want       ip.IPFamily
		skipOnFail bool // IPv6 può non essere disponibile nell'ambiente di test
	}{
		{name: "ipv4", announce: "udp://127.0.0.1:6969/announce", want: ip.IPv4},
		{name: "ipv6", announce: "udp://[::1]:6969/announce", want: ip.IPv6, skipOnFail: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := NewUDPTracker(tt.announce, time.Second, 1)
			if err != nil {
				t.Fatal(err)
			}
			s, err := tr.(*UDPTracker).openSocket()
			if err != nil {
				if tt.skipOnFail {
					t.Skipf("socket not available: %v", err)
				}
				t.Fatalf("unexpected error: %v", err)
			}
			defer s.close()
			if s.family != tt.want {
				t.Fatalf("family = %v, want %v", s.family, tt.want)
			}
		})
	}
}

// ---------- encoding dei pacchetti ----------

func TestNewUDPConnectRequest(t *testing.T) {
	r := newUDPConnectRequest()

	if r.Action != udpActionConnect || len(r.Packet) != udpConnectRequestSize {
		t.Fatalf("unexpected request: %+v", r)
	}
	if got := binary.BigEndian.Uint64(r.Packet[0:8]); got != udpProtocolID {
		t.Errorf("protocol id = %#x, want %#x", got, udpProtocolID)
	}
	if got := be32(r.Packet[8:12]); got != udpActionConnect {
		t.Errorf("action = %d, want %d", got, udpActionConnect)
	}
	if got := tid(r.Packet); got != r.Id {
		t.Errorf("transaction id = %d, want %d", got, r.Id)
	}
}

func TestNewUDPAnnounceRequest(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(r *TrackerRequest)
		wantEvent   uint32
		wantNumWant uint32
	}{
		{name: "started with explicit numwant", wantEvent: 2, wantNumWant: 50},
		{name: "numwant zero means default (-1)", mutate: func(r *TrackerRequest) { r.NumWant = 0 }, wantEvent: 2, wantNumWant: 0xFFFFFFFF},
		{name: "event completed", mutate: func(r *TrackerRequest) { r.Event = EventCompleted }, wantEvent: 1, wantNumWant: 50},
		{name: "event stopped", mutate: func(r *TrackerRequest) { r.Event = EventStopped }, wantEvent: 3, wantNumWant: 50},
		{name: "event none", mutate: func(r *TrackerRequest) { r.Event = EventNone }, wantEvent: 0, wantNumWant: 50},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			if tt.mutate != nil {
				tt.mutate(req)
			}
			var r udpRequest
			if p := recovered(func() { r = newUDPAnnounceRequest(testConnID, 0xCAFEBABE, req) }); p != nil {
				t.Fatalf("newUDPAnnounceRequest panicked: %v", p)
			}
			if len(r.Packet) != udpAnnounceRequestSize {
				t.Fatalf("len = %d, want %d", len(r.Packet), udpAnnounceRequestSize)
			}
			if got := be32(r.Packet[80:84]); got != tt.wantEvent {
				t.Errorf("event = %d, want %d", got, tt.wantEvent)
			}
			if got := be32(r.Packet[92:96]); got != tt.wantNumWant {
				t.Errorf("num_want = %#x, want %#x", got, tt.wantNumWant)
			}
		})
	}
}

func TestNewUDPAnnounceRequestLayout(t *testing.T) {
	req := validRequest()
	var r udpRequest
	if p := recovered(func() { r = newUDPAnnounceRequest(testConnID, 0xCAFEBABE, req) }); p != nil {
		t.Fatalf("newUDPAnnounceRequest panicked: %v", p)
	}
	pkt := r.Packet

	tests := []struct {
		name string
		got  uint64
		want uint64
	}{
		{name: "connection id", got: binary.BigEndian.Uint64(pkt[0:8]), want: testConnID},
		{name: "action", got: uint64(be32(pkt[8:12])), want: uint64(udpActionAnnounce)},
		{name: "transaction id", got: uint64(be32(pkt[12:16])), want: uint64(r.Id)},
		{name: "downloaded", got: binary.BigEndian.Uint64(pkt[56:64]), want: 20},
		{name: "left", got: binary.BigEndian.Uint64(pkt[64:72]), want: 30},
		{name: "uploaded", got: binary.BigEndian.Uint64(pkt[72:80]), want: 10},
		{name: "ip", got: uint64(be32(pkt[84:88])), want: 0},
		{name: "key", got: uint64(be32(pkt[88:92])), want: 0xCAFEBABE},
		{name: "port", got: uint64(binary.BigEndian.Uint16(pkt[96:98])), want: 6881},
	}

	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
	if string(pkt[16:36]) != string(req.InfoHash[:]) {
		t.Error("info hash mismatch")
	}
	if string(pkt[36:56]) != string(req.Peer.PeerId[:]) {
		t.Error("peer id mismatch")
	}
}

func TestConvertRequestEventToUDP(t *testing.T) {
	tests := []struct {
		event TrackerEvent
		want  uint32
	}{
		{event: EventNone, want: 0},
		{event: EventCompleted, want: 1},
		{event: EventStarted, want: 2},
		{event: EventStopped, want: 3},
		{event: TrackerEvent(99), want: 0},
	}

	for _, tt := range tests {
		if got := convertRequestEventToUDP(tt.event); got != tt.want {
			t.Errorf("convertRequestEventToUDP(%d) = %d, want %d", tt.event, got, tt.want)
		}
	}
}

// ---------- decoding delle risposte ----------

func TestDecodeUDPConnectResponse(t *testing.T) {
	tests := []struct {
		name    string
		body    []byte
		wantErr bool
	}{
		{name: "valid", body: connectReply(7, testConnID)},
		{name: "too short", body: make([]byte, 15), wantErr: true},
		{name: "empty", body: nil, wantErr: true},
		{name: "wrong action", body: setAction(connectReply(7, testConnID), udpActionAnnounce), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := decodeUDPConnectResponse(tt.body)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var te *TrackerError
				if !errors.As(err, &te) {
					t.Fatalf("expected *TrackerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if r.TranscationID != 7 || r.ConnectionID != testConnID {
				t.Fatalf("unexpected response: %+v", r)
			}
		})
	}
}

func TestDecodeUDPAnnounceResponse(t *testing.T) {
	tests := []struct {
		name         string
		body         []byte
		family       ip.IPFamily
		wantErr      bool
		wantInterval time.Duration
		wantLeechers int
		wantSeeders  int
		wantPeers    []string
	}{
		// --- casi validi ---
		{
			name: "ipv4 peers", body: announceReply(1, 1800, 3, 7, compactV4), family: ip.IPv4,
			wantInterval: 1800 * time.Second, wantLeechers: 3, wantSeeders: 7, wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name: "ipv6 peers", body: announceReply(1, 60, 0, 0, compactV6), family: ip.IPv6,
			wantInterval: 60 * time.Second, wantPeers: []string{"[::1]:80"},
		},
		{name: "no peers", body: announceReply(1, 60, 1, 2, nil), family: ip.IPv4, wantInterval: 60 * time.Second, wantLeechers: 1, wantSeeders: 2},

		// --- errori ---
		{name: "header too short", body: make([]byte, 19), family: ip.IPv4, wantErr: true},
		{name: "wrong action", body: setAction(announceReply(1, 60, 0, 0, nil), udpActionConnect), family: ip.IPv4, wantErr: true},
		{name: "peers length not multiple of 6", body: announceReply(1, 60, 0, 0, make([]byte, 7)), family: ip.IPv4, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := decodeUDPAnnounceResponse(tt.body, tt.family)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp.Interval != tt.wantInterval || resp.Leechers != tt.wantLeechers || resp.Seeders != tt.wantSeeders {
				t.Errorf("stats = %v/%d/%d, want %v/%d/%d", resp.Interval, resp.Leechers, resp.Seeders, tt.wantInterval, tt.wantLeechers, tt.wantSeeders)
			}
			if got := peerStrings(resp.Peers); !slices.Equal(got, tt.wantPeers) {
				t.Errorf("peers = %q, want %q", got, tt.wantPeers)
			}
		})
	}
}

func TestDecodeUDPError(t *testing.T) {
	tests := []struct {
		name    string
		body    []byte
		wantMsg string
	}{
		{name: "with message", body: errorReply(1, "banned"), wantMsg: "banned"},
		{name: "empty message", body: errorReply(1, ""), wantMsg: "udp error"},
		{name: "header too short", body: make([]byte, 4), wantMsg: "invalid error header"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := decodeUDPError(tt.body)

			var te *TrackerError
			if !errors.As(err, &te) {
				t.Fatalf("expected *TrackerError, got %T: %v", err, err)
			}
			if !strings.Contains(te.Msg, tt.wantMsg) {
				t.Fatalf("msg = %q, want it to contain %q", te.Msg, tt.wantMsg)
			}
		})
	}
}

// ---------- Announce contro un finto tracker ----------

func TestUDPTrackerAnnounceInvalidRequest(t *testing.T) {
	tests := []struct {
		name   string
		nilReq bool
		mutate func(r *TrackerRequest)
	}{
		{name: "nil request", nilReq: true},
		{name: "empty info hash", mutate: func(r *TrackerRequest) { r.InfoHash = [20]byte{} }},
		{name: "negative numwant", mutate: func(r *TrackerRequest) { r.NumWant = -1 }},
		{name: "left does not fit in int64", mutate: func(r *TrackerRequest) { r.Left = uint64(math.MaxInt64) + 1 }},
	}

	tr, err := NewUDPTracker("udp://127.0.0.1:6969/announce", time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			if tt.nilReq {
				req = nil
			} else {
				tt.mutate(req)
			}
			if _, err := tr.Announce(context.Background(), req); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestUDPTrackerAnnounce(t *testing.T) {
	tests := []struct {
		name         string
		script       func(conn net.PacketConn)
		timeout      time.Duration
		retries      int
		wantErr      bool
		wantErrMatch string
		wantPeers    []string
	}{
		// --- casi validi ---
		{name: "success", script: serve(connectOK, announceOK(compactV4)), timeout: time.Second, retries: 3, wantPeers: []string{"127.0.0.1:6881"}},
		{
			name: "ignores packets with wrong transaction id",
			script: serve(
				func(pkt []byte) [][]byte {
					return [][]byte{connectReply(tid(pkt)^0xFFFF, 0xDEAD), connectReply(tid(pkt), testConnID)}
				},
				func(pkt []byte) [][]byte {
					return [][]byte{announceReply(tid(pkt)^1, 1, 1, 1, nil), announceReply(tid(pkt), 900, 1, 2, compactV4)}
				},
			),
			timeout: time.Second, retries: 3, wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name:    "retransmits connect after timeout",
			script:  serve(drop, connectOK, announceOK(compactV4)),
			timeout: 100 * time.Millisecond, retries: 3, wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name:    "retransmits announce after timeout",
			script:  serve(connectOK, drop, announceOK(compactV4)),
			timeout: 100 * time.Millisecond, retries: 3, wantPeers: []string{"127.0.0.1:6881"},
		},

		// --- errori ---
		{
			name:    "tracker error",
			script:  serve(reply(func(tid uint32) []byte { return errorReply(tid, "banned") })),
			timeout: time.Second, retries: 3, wantErr: true, wantErrMatch: "banned",
		},
		{
			name:    "truncated connect response",
			script:  serve(reply(func(tid uint32) []byte { return connectReply(tid, testConnID)[:12] })),
			timeout: time.Second, retries: 3, wantErr: true, wantErrMatch: "invalid connect header",
		},
		{
			name: "wrong action in connect response",
			script: serve(reply(func(tid uint32) []byte {
				return setAction(connectReply(tid, testConnID), udpActionAnnounce)
			})),
			timeout: time.Second, retries: 3, wantErr: true, wantErrMatch: "invalid action",
		},
		{
			name: "wrong action in announce response",
			script: serve(connectOK, reply(func(tid uint32) []byte {
				return setAction(announceReply(tid, 60, 0, 0, nil), udpActionConnect)
			})),
			timeout: time.Second, retries: 3, wantErr: true, wantErrMatch: "invalid action",
		},
		{name: "malformed peers", script: serve(connectOK, announceOK(make([]byte, 7))), timeout: time.Second, retries: 3, wantErr: true},
		{
			name:    "gives up after retries",
			script:  silent,
			timeout: 20 * time.Millisecond, retries: 2, wantErr: true, wantErrMatch: "did not respond",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			announce := newFakeUDPTracker(t, tt.script)
			tr, err := NewUDPTracker(announce, tt.timeout, tt.retries)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			resp, err := announceSafe(t, tr, ctx, validRequest())

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.wantErrMatch != "" && !strings.Contains(err.Error(), tt.wantErrMatch) {
					t.Fatalf("err = %q, want it to contain %q", err, tt.wantErrMatch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := peerStrings(resp.Peers); !slices.Equal(got, tt.wantPeers) {
				t.Fatalf("peers = %q, want %q", got, tt.wantPeers)
			}
		})
	}
}

func TestUDPTrackerAnnouncePackets(t *testing.T) {
	got := make(chan []byte, 2)
	capture := func(next step) step {
		return func(pkt []byte) [][]byte {
			got <- pkt
			return next(pkt)
		}
	}
	announce := newFakeUDPTracker(t, serve(capture(connectOK), capture(announceOK(compactV4))))
	tr, err := NewUDPTracker(announce, time.Second, 3)
	if err != nil {
		t.Fatal(err)
	}
	req := validRequest()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := announceSafe(t, tr, ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	connectPkt, announcePkt := <-got, <-got
	if len(connectPkt) != udpConnectRequestSize || binary.BigEndian.Uint64(connectPkt[0:8]) != udpProtocolID {
		t.Errorf("bad connect packet: %x", connectPkt)
	}
	if len(announcePkt) != udpAnnounceRequestSize {
		t.Fatalf("announce packet len = %d, want %d", len(announcePkt), udpAnnounceRequestSize)
	}
	if binary.BigEndian.Uint64(announcePkt[0:8]) != testConnID {
		t.Error("announce must use the connection id received from connect")
	}
	if be32(announcePkt[88:92]) != tr.(*UDPTracker).Key {
		t.Error("announce key != tracker key")
	}
	if binary.BigEndian.Uint16(announcePkt[96:98]) != req.Peer.Port {
		t.Error("announce port mismatch")
	}
}

func TestUDPTrackerAnnounceRetransmitsSamePacket(t *testing.T) {
	got := make(chan []byte, 2)
	capture := func(next step) step {
		return func(pkt []byte) [][]byte {
			got <- pkt
			return next(pkt)
		}
	}
	announce := newFakeUDPTracker(t, serve(capture(drop), capture(connectOK), announceOK(compactV4)))
	tr, err := NewUDPTracker(announce, 100*time.Millisecond, 3)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := announceSafe(t, tr, ctx, validRequest()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if first, second := <-got, <-got; string(first) != string(second) {
		t.Fatal("a retransmission must resend the same packet (same transaction id)")
	}
}

func TestUDPTrackerAnnounceContext(t *testing.T) {
	tests := []struct {
		name         string
		cancelBefore bool
		deadline     time.Duration
		wantIs       error
	}{
		{name: "cancelled before start", cancelBefore: true, wantIs: context.Canceled},
		{name: "deadline while waiting", deadline: 200 * time.Millisecond, wantIs: context.DeadlineExceeded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			announce := newFakeUDPTracker(t, silent)
			tr, err := NewUDPTracker(announce, time.Second, 3)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tt.deadline > 0 {
				ctx, cancel = context.WithTimeout(context.Background(), tt.deadline)
			}
			defer cancel()
			if tt.cancelBefore {
				cancel()
			}

			start := time.Now()
			_, err = announceSafe(t, tr, ctx, validRequest())

			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Errorf("Announce took %v to honour the context", elapsed)
			}
			if !errors.Is(err, tt.wantIs) {
				t.Errorf("err = %v, want it to wrap %v", err, tt.wantIs)
			}
		})
	}
}
