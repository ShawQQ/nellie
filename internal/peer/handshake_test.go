package peer

import (
	"bytes"
	"errors"
	"testing"
)

func TestHandshakeCreate(t *testing.T) {
	var infoHash [20]byte
	var peerId PeerId
	for i := range infoHash {
		infoHash[i] = byte(i + 1)
		peerId[i] = byte(0xF0 - i)
	}
	h := NewHandshake(infoHash, peerId)
	h.Reserved[5] = 0x10 // bit dell'extension protocol (BEP 10)

	raw := h.Create()

	if len(raw) != 68 {
		t.Fatalf("len(Create()) = %d, want 68", len(raw))
	}
	if raw[0] != 19 {
		t.Errorf("pstrlen = %d, want 19", raw[0])
	}
	if string(raw[1:20]) != "BitTorrent protocol" {
		t.Errorf("pstr = %q", raw[1:20])
	}
	if !bytes.Equal(raw[20:28], h.Reserved[:]) || raw[25] != 0x10 {
		t.Errorf("reserved = %v, want %v", raw[20:28], h.Reserved)
	}
	if !bytes.Equal(raw[28:48], infoHash[:]) {
		t.Errorf("info hash = %v, want %v", raw[28:48], infoHash)
	}
	if !bytes.Equal(raw[48:68], peerId[:]) {
		t.Errorf("peer id = %v, want %v", raw[48:68], peerId)
	}
}

func TestNewHandshakeHasNoReservedBits(t *testing.T) {
	h := NewHandshake([20]byte{1}, PeerId{2})

	if h.Reserved != [ReservedLength]byte{} {
		t.Errorf("Reserved = %v, want all zeros", h.Reserved)
	}
}

func TestHandshakeCreateIsRepeatable(t *testing.T) {
	h := NewHandshake([20]byte{1, 2, 3}, PeerId{'-', 'N', 'L'})

	first, second := h.Create(), h.Create()

	if !bytes.Equal(first, second) {
		t.Error("due chiamate a Create() danno risultati diversi")
	}
	first[0] = 0 // il chiamante può modificare il risultato senza effetti sull'handshake
	if h.Create()[0] != 19 {
		t.Error("Create() restituisce memoria condivisa con l'handshake")
	}
}

func TestHandshakeVerifyInfoHash(t *testing.T) {
	want := [20]byte{1, 2, 3}
	h := NewHandshake(want, PeerId{})

	if err := h.VerifyInfoHash(want); err != nil {
		t.Errorf("VerifyInfoHash(uguale) = %v, want nil", err)
	}

	for i := 0; i < len(want); i++ {
		other := want
		other[i] ^= 0xFF
		err := h.VerifyInfoHash(other)

		var pe *PeerError
		if !errors.As(err, &pe) {
			t.Errorf("differenza al byte %d: error = %v (%T), want *PeerError", i, err, err)
		}
	}
}
