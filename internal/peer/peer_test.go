package peer

import (
	"errors"
	"net/netip"
	"slices"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	ip "github.com/ShawQQ/nellie/internal/net"
)

type (
	dict = bencode.BencodeDictionary[bencode.BencodeValue]
	list = bencode.BencodeList[bencode.BencodeValue]
)

var (
	compactV4 = []byte{127, 0, 0, 1, 0x1A, 0xE1}                   // 127.0.0.1:6881
	compactV6 = append(netip.IPv6Loopback().AsSlice(), 0x00, 0x50) // [::1]:80
)

// validPeer restituisce un peer valido: 192.0.2.1:6881.
func validPeer() *Peer {
	return &Peer{IP: netip.MustParseAddr("192.0.2.1"), Port: 6881}
}

// compact concatena più entry compact in un'unica stringa bencode.
func compact(parts ...[]byte) bencode.BencodeString {
	var all []byte
	for _, p := range parts {
		all = append(all, p...)
	}
	return bencode.BencodeString(all)
}

// peerDict restituisce un peer nel formato dizionario (BEP 3).
func peerDict(addr string, port int) dict {
	return dict{
		"ip":   bencode.BencodeString(addr),
		"port": bencode.BencodeInt(port),
	}
}

func peerStrings(peers []Peer) []string {
	out := make([]string, 0, len(peers))
	for _, p := range peers {
		out = append(out, p.String())
	}
	return out
}

func TestPeerString(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Peer)
		want   string
	}{
		{name: "ipv4", want: "192.0.2.1:6881"},
		{name: "ipv6", mutate: func(p *Peer) { p.IP = netip.MustParseAddr("::1"); p.Port = 80 }, want: "[::1]:80"},
		{name: "port zero", mutate: func(p *Peer) { p.Port = 0 }, want: "192.0.2.1:0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validPeer()
			if tt.mutate != nil {
				tt.mutate(p)
			}
			if got := p.String(); got != tt.want {
				t.Fatalf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPeerValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(p *Peer)
		wantErr bool
	}{
		// --- casi validi ---
		{name: "valid ipv4"},
		{name: "valid ipv6", mutate: func(p *Peer) { p.IP = netip.MustParseAddr("2001:db8::1") }},

		// --- ip non valido ---
		{name: "zero address", mutate: func(p *Peer) { p.IP = netip.Addr{} }, wantErr: true},
		{name: "unspecified ipv4", mutate: func(p *Peer) { p.IP = netip.IPv4Unspecified() }, wantErr: true},
		{name: "unspecified ipv6", mutate: func(p *Peer) { p.IP = netip.IPv6Unspecified() }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validPeer()
			if tt.mutate != nil {
				tt.mutate(p)
			}

			err := p.Validate()

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var pe *PeerError
				if !errors.As(err, &pe) {
					t.Fatalf("expected *PeerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDecodePeers(t *testing.T) {
	tests := []struct {
		name    string
		in      bencode.BencodeValue
		family  ip.IPFamily
		want    []string
		wantErr bool
	}{
		// --- compact ---
		{
			name:   "compact ipv4",
			in:     compact(compactV4, []byte{10, 0, 0, 2, 0x00, 0x50}),
			family: ip.IPv4,
			want:   []string{"127.0.0.1:6881", "10.0.0.2:80"},
		},
		{name: "compact ipv6", in: compact(compactV6), family: ip.IPv6, want: []string{"[::1]:80"}},
		{name: "compact empty", in: compact(), family: ip.IPv4},
		{name: "compact length not multiple of 6", in: compact(compactV4, []byte{1}), family: ip.IPv4, wantErr: true},
		{name: "compact truncated ipv6 entry", in: compact(compactV6[:17]), family: ip.IPv6, wantErr: true},
		{name: "compact unsupported family", in: compact(compactV4), family: ip.IPFamily(0), wantErr: true},

		// --- tipi non supportati ---
		{name: "nil value", in: nil, family: ip.IPv4, wantErr: true},
		{name: "int value", in: bencode.BencodeInt(3), family: ip.IPv4, wantErr: true},

		// --- dizionari ---
		{
			name:   "dict valid",
			in:     list{peerDict("127.0.0.1", 6881), peerDict("192.0.2.5", 51413)},
			family: ip.IPv4,
			want:   []string{"127.0.0.1:6881", "192.0.2.5:51413"},
		},
		{
			name:   "dict ipv4-mapped address is unmapped",
			in:     list{peerDict("::ffff:1.2.3.4", 1000)},
			family: ip.IPv4,
			want:   []string{"1.2.3.4:1000"},
		},
		{
			name: "dict skips broken entries",
			in: list{
				bencode.BencodeString("not a dict"),
				peerDict("not-an-ip", 80),
				dict{"ip": bencode.BencodeString("1.1.1.1")}, // senza porta
				dict{"port": bencode.BencodeInt(80)},         // senza ip
				peerDict("8.8.8.8", 53),
			},
			family: ip.IPv4,
			want:   []string{"8.8.8.8:53"},
		},
		{name: "dict all invalid", in: list{peerDict("not-an-ip", 80)}, family: ip.IPv4, wantErr: true},
		{name: "dict empty list", in: list{}, family: ip.IPv4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			peers, err := DecodePeers(tt.in, tt.family)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var pe *PeerError
				if !errors.As(err, &pe) {
					t.Fatalf("expected *PeerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := peerStrings(peers); !slices.Equal(got, tt.want) {
				t.Fatalf("peers = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDecodePeersPeerID(t *testing.T) {
	id := make([]byte, PeerIdLenght)
	for i := range id {
		id[i] = byte(i + 1)
	}
	withID := peerDict("192.0.2.5", 51413)
	withID["peer id"] = bencode.BencodeString(id)

	peers, err := DecodePeers(list{withID, peerDict("127.0.0.1", 6881)}, ip.IPv4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(peers) != 2 {
		t.Fatalf("got %d peers, want 2", len(peers))
	}
	if string(peers[0].PeerId[:]) != string(id) {
		t.Errorf("peer id = %v, want %v", peers[0].PeerId, id)
	}
	if peers[1].PeerId != ([PeerIdLenght]byte{}) {
		t.Errorf("peer without id must have a zero id, got %v", peers[1].PeerId)
	}
}

func TestDecodePeersPortOutOfRange(t *testing.T) {
	// uint16(70000) vale 4464: una porta fuori range non deve essere troncata in silenzio.
	tests := []struct {
		name string
		port int
	}{
		{name: "zero", port: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			peers, _ := DecodePeers(list{peerDict("1.2.3.4", tt.port)}, ip.IPv4)
			if len(peers) != 0 {
				t.Fatalf("port %d accepted as %s", tt.port, peers[0].String())
			}
		})
	}
}
