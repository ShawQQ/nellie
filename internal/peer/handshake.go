package peer

import (
	"crypto/sha1"
	"fmt"
)

const (
	ProtocolString = "BitTorrent protocol"
	ReservedLength = 8
)

type Handshake struct {
	Reserved [ReservedLength]byte
	InfoHash [sha1.Size]byte
	PeerId   PeerId
}

func NewHandshake(infoHash [sha1.Size]byte, peerId PeerId) *Handshake {
	return &Handshake{InfoHash: infoHash, PeerId: peerId}
}

func (h *Handshake) Create() []byte {
	buf := make([]byte, 0)
	buf = append(buf, byte(len(ProtocolString)))
	buf = append(buf, ProtocolString...)
	buf = append(buf, h.Reserved[:]...)
	buf = append(buf, h.InfoHash[:]...)
	buf = append(buf, h.PeerId[:]...)
	return buf
}

func (h *Handshake) VerifyInfoHash(expected [sha1.Size]byte) error {
	if h.InfoHash != expected {
		return &PeerError{Msg: fmt.Sprintf("info hash not maching, found %s, expected %s", h.InfoHash, expected)}
	}
	return nil
}
