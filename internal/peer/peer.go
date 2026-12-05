package peer

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"

	"github.com/ShawQQ/nellie/internal/bencode"
)

const (
	PeerIdLenght = 20
)

type Peer struct {
	PeerId [PeerIdLenght]byte
	Ip     netip.Addr
	Port   uint16
}

func (p *Peer) String() string {
	return net.JoinHostPort(p.Ip.String(), strconv.FormatUint(uint64(p.Port), 10))
}

func (p *Peer) Validate() error {
	if !p.Ip.IsValid() {
		return &PeerError{Msg: fmt.Sprintf("peer %v has no valid ip, found %s", p.PeerId, p.Ip)}
	}
	if p.Ip.IsUnspecified() {
		return &PeerError{Msg: fmt.Sprintf("peer %v ip is unspecified, found %s", p.PeerId, p.Ip)}
	}
	return nil
}

func DecodePeers(v bencode.BencodeValue) ([]Peer, error) {
	switch p := v.(type) {
	case bencode.BencodeString:
		return decodeCompactPeers([]byte(p))
	case bencode.BencodeList[bencode.BencodeValue]:
		return decodePeerDicts(p)
	default:
		return nil, &PeerError{Msg: fmt.Sprintf("invalid peer found: unexpected type %T", v)}
	}
}

func decodePeerDicts(l bencode.BencodeList[bencode.BencodeValue]) ([]Peer, error) {
	peers := make([]Peer, 0, 0)
	errs := make([]error, 0, 0)
	for _, item := range l {
		d, ok := item.(bencode.BencodeDictionary[bencode.BencodeValue])
		if !ok {
			errs = append(errs, &PeerError{Msg: fmt.Sprintf("malformed peer info dictionary, found %v", d)})
			continue
		}
		ipStr, ok := d["ip"].(bencode.BencodeString)
		if !ok {
			continue
		}
		port, ok := d["port"].(bencode.BencodeInt)
		if !ok {
			continue
		}
		ip, err := netip.ParseAddr(string(ipStr))
		if err != nil {
			errs = append(errs, &PeerError{Msg: fmt.Sprintf("invalid ip address found in peer, %s", err)})
			continue
		}
		peers = append(peers, Peer{Ip: ip.Unmap(), Port: uint16(port)})
	}
	if len(peers) == 0 { //nessun peer valido trovato, ritorna errore
		return nil, errors.Join(errs...)
	}
	return peers, nil
}

func decodeCompactPeers(data []byte) ([]Peer, error) {
	return nil, nil
}
