package peer

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/net/ip"
)

const (
	PeerIdLenght = 20
)

type PeerId [PeerIdLenght]byte

type Peer struct {
	PeerId   PeerId
	IP       netip.Addr
	Port     uint16
	Bitfield Bitfield
}

func (p *Peer) String() string {
	return net.JoinHostPort(p.IP.String(), strconv.FormatUint(uint64(p.Port), 10))
}

func (p *Peer) Validate() error {
	if !p.IP.IsValid() {
		return &PeerError{Msg: fmt.Sprintf("peer %v has no valid IP, found %s", p.PeerId, p.IP)}
	}
	if p.IP.IsUnspecified() {
		return &PeerError{Msg: fmt.Sprintf("peer %v IP is unspecified, found %s", p.PeerId, p.IP)}
	}
	if p.Port <= 0 {
		return &PeerError{Msg: fmt.Sprintf("peer %v has invalid port, found %d", p.PeerId, p.Port)}
	}
	return nil
}

func DecodePeers(v bencode.BencodeValue, family ip.IPFamily) ([]Peer, error) {
	switch p := v.(type) {
	case bencode.BencodeString:
		return decodeCompactPeers([]byte(p), family)
	case bencode.BencodeList[bencode.BencodeValue]:
		return decodePeerDicts(p)
	default:
		return nil, &PeerError{Msg: fmt.Sprintf("invalid peer found: unexpected type %T", v)}
	}
}

func decodePeerDicts(l bencode.BencodeList[bencode.BencodeValue]) ([]Peer, error) {
	peers := make([]Peer, 0)
	errs := make([]error, 0)
	for _, item := range l {
		d, ok := item.(bencode.BencodeDictionary[bencode.BencodeValue])
		if !ok {
			errs = append(errs, &PeerError{Msg: fmt.Sprintf("malformed peer info dictionary, found %v", d)})
			continue
		}
		IPStr, ok := d["ip"].(bencode.BencodeString)
		if !ok {
			continue
		}
		port, ok := d["port"].(bencode.BencodeInt)
		if !ok {
			continue
		}
		IP, err := netip.ParseAddr(string(IPStr))
		if err != nil {
			errs = append(errs, &PeerError{Msg: fmt.Sprintf("invalid IP address found in peer, %s", err)})
			continue
		}
		peer := Peer{IP: IP.Unmap(), Port: uint16(port)}
		err = peer.Validate()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		id, ok := d["peer id"].(bencode.BencodeString)
		if ok {
			copy(peer.PeerId[:], id)
		}
		peers = append(peers, peer)
	}
	if len(peers) == 0 { //nessun peer valido trovato, ritorna errore
		return nil, errors.Join(errs...)
	}
	slog.Info("Received peers from tracker", "peers", peers)
	return peers, nil
}

func decodeCompactPeers(data []byte, family ip.IPFamily) ([]Peer, error) {
	addrSize := family.AddrSize()
	if addrSize == 0 {
		return nil, &PeerError{Msg: "unsupported ip family"}
	}
	entrySize := addrSize + 2 //ip + port size
	if len(data)%entrySize != 0 {
		return nil, &PeerError{Msg: fmt.Sprintf("compact peers length %d is invalid, expected multiple of %d", len(data), entrySize)}
	}
	peers := make([]Peer, 0)
	errs := make([]error, 0)
	for entry := data; len(entry) > 0; entry = entry[entrySize:] {
		peerIp, ok := netip.AddrFromSlice(entry[:addrSize])
		if !ok {
			errs = append(errs, &PeerError{Msg: fmt.Sprintf("invalid IP address found in peer, %s", peerIp)})
			continue
		}
		peer := Peer{
			IP:   peerIp,
			Port: binary.BigEndian.Uint16(entry[addrSize:entrySize]),
		}
		err := peer.Validate()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		peers = append(peers, peer)
	}
	if len(peers) == 0 {
		return nil, errors.Join(errs...)
	}
	slog.Info("Received peers from tracker", "peers", peers)
	return peers, nil
}
