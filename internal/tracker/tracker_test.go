package tracker

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

var (
	compactV4 = []byte{127, 0, 0, 1, 0x1A, 0xE1}                   // 127.0.0.1:6881
	compactV6 = append(netip.IPv6Loopback().AsSlice(), 0x00, 0x50) // [::1]:80
)

// makePieces genera n hash SHA-1 fittizi (20 byte ciascuno).
func makePieces(n int) bencode.BencodeString {
	return bencode.BencodeString(strings.Repeat("x", n*sha1.Size))
}

func validInfoHash() [sha1.Size]byte {
	var h [sha1.Size]byte
	for i := range h {
		h[i] = byte(i + 1)
	}
	return h
}

// validPeer restituisce il peer locale usato nelle richieste: 192.0.2.10:6881.
// Il peer id contiene byte non stampabili per stressare l'escaping.
func validPeer() peer.Peer {
	var id [peer.PeerIdLenght]byte
	for i := range id {
		id[i] = byte(0xA0 + i)
	}
	return peer.Peer{PeerId: id, IP: netip.MustParseAddr("192.0.2.10"), Port: 6881}
}

// validRequest restituisce una richiesta valida (started, numwant 50).
func validRequest() *TrackerRequest {
	return &TrackerRequest{
		InfoHash:   validInfoHash(),
		Peer:       validPeer(),
		Uploaded:   10,
		Downloaded: 20,
		Left:       30,
		Compact:    true,
		Event:      EventStarted,
		NumWant:    50,
	}
}

// validMetadata restituisce metadata validi per un torrent a file singolo:
// 32768 byte con pezzi da 16384 -> 2 hash.
func validMetadata() *torrent.TorrentMetadata {
	return &torrent.TorrentMetadata{
		Announce: "http://tracker.example.com/announce",
		Info: torrent.TorrentInfo{
			PieceLength: 16384,
			Pieces:      makePieces(2),
			Name:        "file.bin",
			FileLength:  32768,
		},
		InfoHash:  validInfoHash(),
		TotalSize: 32768,
	}
}

// peerStrings converte i peer in "ip:porta" per confronti leggibili.
func peerStrings(peers []peer.Peer) []string {
	out := make([]string, 0, len(peers))
	for _, p := range peers {
		out = append(out, p.String())
	}
	return out
}

// recovered esegue f e ritorna il valore di un eventuale panic (nil se non c'è).
// Trasforma i panic del codice sotto test in fallimenti leggibili invece di
// far crollare l'intero binario di test.
func recovered(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

// httpOKBody costruisce una risposta bencode valida con i peer compact indicati.
func httpOKBody(peers []byte) []byte {
	return fmt.Appendf(nil, "d8:intervali1800e5:peers%d:%se", len(peers), peers)
}

// newTrackerServer avvia un finto tracker HTTP che risponde sempre con status e body
// e ritorna il suo announce URL.
func newTrackerServer(t *testing.T, status int, body []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/announce"
}

// deadURL ritorna un announce URL su una porta chiusa (connection refused).
func deadURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL + "/announce"
	srv.Close()
	return u
}

func TestNewTracker(t *testing.T) {
	tests := []struct {
		name     string
		announce string
		wantType string
		wantErr  bool
	}{
		// --- schemi supportati ---
		{name: "http", announce: "http://tracker.example.com/announce", wantType: "*tracker.HTTPTracker"},
		{name: "https", announce: "https://tracker.example.com/announce", wantType: "*tracker.HTTPTracker"},
		{name: "uppercase scheme", announce: "HTTP://tracker.example.com/announce", wantType: "*tracker.HTTPTracker"},
		{name: "udp", announce: "udp://tracker.example.com:6969/announce", wantType: "*tracker.UDPTracker"},

		// --- non supportati / malformati ---
		{name: "unsupported scheme", announce: "ftp://tracker.example.com/announce", wantErr: true},
		{name: "no scheme", announce: "tracker.example.com/announce", wantErr: true},
		{name: "malformed url", announce: "://bad", wantErr: true},
		{name: "empty", announce: "", wantErr: true},
		{name: "udp without port", announce: "udp://tracker.example.com/announce", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				tr  Tracker
				err error
			)
			if p := recovered(func() { tr, err = NewTracker(tt.announce) }); p != nil {
				t.Fatalf("NewTracker panicked: %v", p)
			}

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
			if got := fmt.Sprintf("%T", tr); got != tt.wantType {
				t.Fatalf("type = %s, want %s", got, tt.wantType)
			}
		})
	}
}

func TestTrackerURLs(t *testing.T) {
	type list = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]

	tests := []struct {
		name     string
		announce string
		list     list
		want     []string
	}{
		{name: "announce only", announce: "http://a/announce", want: []string{"http://a/announce"}},
		{
			name:     "announce-list overrides announce (BEP 12)",
			announce: "http://ignored/announce",
			list:     list{{"http://a/announce", "udp://b:1"}, {"http://c/announce"}},
			want:     []string{"http://a/announce", "udp://b:1", "http://c/announce"},
		},
		{
			name: "empty entries are skipped",
			list: list{{"", "http://a/announce"}, {}, {""}},
			want: []string{"http://a/announce"},
		},
		{
			name:     "announce-list without usable urls falls back to announce",
			announce: "http://a/announce",
			list:     list{{}, {""}},
			want:     []string{"http://a/announce"},
		},
		{name: "nothing at all"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &torrent.TorrentMetadata{Announce: tt.announce, AnnounceList: tt.list}
			if got := trackerURLs(m); !slices.Equal(got, tt.want) {
				t.Fatalf("trackerURLs() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFetchPeers(t *testing.T) {
	type list = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]

	okURL := func(t *testing.T) string { return newTrackerServer(t, http.StatusOK, httpOKBody(compactV4)) }

	tests := []struct {
		name         string
		metadata     func(t *testing.T) *torrent.TorrentMetadata
		localPeer    func() *peer.Peer
		cancel       bool
		wantPeers    []string
		wantErr      bool
		wantErrIs    error
		wantErrMatch string
	}{
		// --- casi validi ---
		{
			name: "announce answers",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.Announce = okURL(t)
				return m
			},
			wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name: "announce-list is used instead of announce",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.Announce = deadURL(t)
				m.AnnounceList = list{{bencode.BencodeString(okURL(t))}}
				return m
			},
			wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name: "falls back to the next tracker",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.AnnounceList = list{
					{bencode.BencodeString(newTrackerServer(t, http.StatusInternalServerError, []byte("oops")))},
					{bencode.BencodeString(okURL(t))},
				}
				return m
			},
			wantPeers: []string{"127.0.0.1:6881"},
		},

		// --- errori ---
		{
			name: "all trackers fail",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.AnnounceList = list{{"ftp://example.com/announce", bencode.BencodeString(deadURL(t))}}
				return m
			},
			wantErr:      true,
			wantErrMatch: "unsupported scheme",
		},
		{
			name: "context cancelled",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.Announce = okURL(t)
				return m
			},
			cancel:    true,
			wantErr:   true,
			wantErrIs: context.Canceled,
		},
		{
			name: "no tracker",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.Announce = ""
				return m
			},
			wantErr:      true,
			wantErrMatch: "no tracker",
		},
		{name: "nil metadata", metadata: func(t *testing.T) *torrent.TorrentMetadata { return nil }, wantErr: true},
		{
			name: "nil peer",
			metadata: func(t *testing.T) *torrent.TorrentMetadata {
				m := validMetadata()
				m.Announce = okURL(t)
				return m
			},
			localPeer: func() *peer.Peer { return nil },
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.metadata(t)
			p := new(peer.Peer)
			*p = validPeer()
			if tt.localPeer != nil {
				p = tt.localPeer()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				cancel()
			}

			var (
				resp *AnnounceResponse
				err  error
			)
			if r := recovered(func() { resp, err = FetchPeers(ctx, m, p) }); r != nil {
				t.Fatalf("FetchPeers panicked: %v", r)
			}

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
					t.Fatalf("err = %v, want %v", err, tt.wantErrIs)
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

func TestFetchPeersStopsAtFirstGoodTracker(t *testing.T) {
	type list = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]

	var secondHits atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
		w.Write(httpOKBody(compactV4))
	}))
	defer second.Close()

	m := validMetadata()
	m.AnnounceList = list{{
		bencode.BencodeString(newTrackerServer(t, http.StatusOK, httpOKBody(compactV4))),
		bencode.BencodeString(second.URL + "/announce"),
	}}
	p := validPeer()

	if _, err := FetchPeers(context.Background(), m, &p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := secondHits.Load(); got != 0 {
		t.Fatalf("second tracker contacted %d times, want 0", got)
	}
}
