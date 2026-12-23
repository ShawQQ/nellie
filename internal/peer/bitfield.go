package peer

import "fmt"

type Bitfield struct {
	Bits      []byte
	NumPieces int
}

func NewBitfield(numPieces int) *Bitfield {
	if numPieces < 0 {
		numPieces = 0
	}
	return &Bitfield{Bits: make([]byte, (numPieces+7)/8), NumPieces: numPieces}
}

func CreateBitfield(payload []byte) *Bitfield {
	bits := make([]byte, len(payload))
	copy(bits, payload)
	return &Bitfield{Bits: bits, NumPieces: len(bits) * 8}
}

func (b *Bitfield) SetNumPieces(numPieces int) error {
	if numPieces <= 0 {
		return &MessageError{Msg: fmt.Sprintf("invalid number of pieces: %d", numPieces)}
	}
	want := (numPieces + 7) / 8
	if len(b.Bits) != want {
		return &MessageError{Msg: fmt.Sprintf("payload has wrong size, found %d, expected %d", len(b.Bits), want)}
	}
	b.NumPieces = numPieces
	return nil
}

func (b *Bitfield) HasPiece(index int) bool {
	if index < 0 || index >= b.NumPieces {
		return false
	}
	return b.Bits[index/8]>>(7-uint8(index%8))&1 == 1
}

func (b *Bitfield) SetPiece(index int) bool {
	if index < 0 || index >= b.NumPieces {
		return false
	}
	b.Bits[index/8] |= 1 << (7 - uint8(index%8))
	return true
}
