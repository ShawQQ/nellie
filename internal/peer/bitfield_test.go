package peer

import (
	"bytes"
	"testing"
)

func TestNewBitfield(t *testing.T) {
	tests := []struct {
		numPieces     int
		wantBytes     int
		wantNumPieces int
	}{
		{-5, 0, 0}, // un numero negativo diventa zero
		{0, 0, 0},
		{1, 1, 1},
		{7, 1, 7},
		{8, 1, 8},
		{9, 2, 9},
		{16, 2, 16},
		{17, 3, 17},
		{3032, 379, 3032},
	}
	for _, tt := range tests {
		b := NewBitfield(tt.numPieces)
		if len(b.Bits) != tt.wantBytes || b.NumPieces != tt.wantNumPieces {
			t.Errorf("NewBitfield(%d) = %d byte, %d pezzi; want %d byte, %d pezzi",
				tt.numPieces, len(b.Bits), b.NumPieces, tt.wantBytes, tt.wantNumPieces)
		}
		for _, v := range b.Bits {
			if v != 0 {
				t.Errorf("NewBitfield(%d) non è vuoto: %v", tt.numPieces, b.Bits)
				break
			}
		}
	}
}

func TestCreateBitfield(t *testing.T) {
	t.Run("copia il payload", func(t *testing.T) {
		payload := []byte{0xFF, 0x80}

		b := CreateBitfield(payload)
		payload[0] = 0

		if b.Bits[0] != 0xFF {
			t.Error("il bitfield condivide la memoria con il payload")
		}
	})
	t.Run("il numero di pezzi è un limite superiore", func(t *testing.T) {
		for size, want := range map[int]int{0: 0, 1: 8, 2: 16, 379: 3032} {
			if got := CreateBitfield(make([]byte, size)).NumPieces; got != want {
				t.Errorf("CreateBitfield(%d byte).NumPieces = %d, want %d", size, got, want)
			}
		}
	})
}

func TestBitfieldSetNumPieces(t *testing.T) {
	tests := []struct {
		name      string
		payload   []byte
		numPieces int
		wantErr   bool
	}{
		{"esattamente 16 pezzi", []byte{0xFF, 0xFF}, 16, false},
		{"9 pezzi, bit di riempimento a zero", []byte{0xFF, 0x80}, 9, false},
		{"10 pezzi", []byte{0xFF, 0xC0}, 10, false},
		{"un solo byte per 1 pezzo", []byte{0x80}, 1, false},
		{"troppi pochi byte", []byte{0xFF, 0xFF}, 17, true},
		{"troppi byte", []byte{0xFF, 0xFF}, 8, true},
		{"zero pezzi", []byte{0xFF}, 0, true},
		{"numero negativo", []byte{0xFF}, -1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := CreateBitfield(tt.payload)
			before := b.NumPieces

			err := b.SetNumPieces(tt.numPieces)

			if (err != nil) != tt.wantErr {
				t.Fatalf("SetNumPieces(%d) error = %v, wantErr %v", tt.numPieces, err, tt.wantErr)
			}
			if tt.wantErr {
				if b.NumPieces != before {
					t.Errorf("NumPieces cambiato da %d a %d nonostante l'errore", before, b.NumPieces)
				}
				return
			}
			if b.NumPieces != tt.numPieces {
				t.Errorf("NumPieces = %d, want %d", b.NumPieces, tt.numPieces)
			}
		})
	}
}

func TestBitfieldSetPieceBitOrder(t *testing.T) {
	// il pezzo 0 è il bit più significativo del primo byte
	tests := []struct {
		piece    int
		wantByte int
		wantMask byte
	}{
		{0, 0, 0x80},
		{1, 0, 0x40},
		{7, 0, 0x01},
		{8, 1, 0x80},
		{15, 1, 0x01},
	}
	for _, tt := range tests {
		b := NewBitfield(16)

		if !b.SetPiece(tt.piece) {
			t.Fatalf("SetPiece(%d) = false, want true", tt.piece)
		}

		want := make([]byte, 2)
		want[tt.wantByte] = tt.wantMask
		if !bytes.Equal(b.Bits, want) {
			t.Errorf("dopo SetPiece(%d): Bits = %08b, want %08b", tt.piece, b.Bits, want)
		}
		if !b.HasPiece(tt.piece) {
			t.Errorf("HasPiece(%d) = false dopo SetPiece", tt.piece)
		}
	}
}

func TestBitfieldSetPieceKeepsOtherBits(t *testing.T) {
	b := NewBitfield(16)

	for _, p := range []int{0, 1, 2, 9} {
		b.SetPiece(p)
	}

	if !bytes.Equal(b.Bits, []byte{0xE0, 0x40}) {
		t.Errorf("Bits = %08b, want [11100000 01000000]", b.Bits)
	}
	for p := 0; p < 16; p++ {
		want := p == 0 || p == 1 || p == 2 || p == 9
		if got := b.HasPiece(p); got != want {
			t.Errorf("HasPiece(%d) = %v, want %v", p, got, want)
		}
	}
}

func TestBitfieldSetPieceIsIdempotent(t *testing.T) {
	b := NewBitfield(8)

	b.SetPiece(3)
	b.SetPiece(3)

	if !bytes.Equal(b.Bits, []byte{0x10}) {
		t.Errorf("Bits = %08b, want 00010000", b.Bits)
	}
}

func TestBitfieldOutOfRange(t *testing.T) {
	for _, index := range []int{-1, -100, 10, 11, 16, 1000} {
		b := NewBitfield(10)

		if b.SetPiece(index) {
			t.Errorf("SetPiece(%d) = true, want false", index)
		}
		if b.HasPiece(index) {
			t.Errorf("HasPiece(%d) = true, want false", index)
		}
		if !bytes.Equal(b.Bits, make([]byte, 2)) {
			t.Errorf("SetPiece(%d) fuori range ha modificato i bit: %08b", index, b.Bits)
		}
	}
}

func TestBitfieldRespectsNumPiecesAfterSetNumPieces(t *testing.T) {
	// i byte coprono 16 pezzi, ma il torrent ne ha 10: i pezzi 10..15 non esistono
	b := CreateBitfield([]byte{0xFF, 0xC0})
	if err := b.SetNumPieces(10); err != nil {
		t.Fatal(err)
	}

	if !b.HasPiece(9) {
		t.Error("HasPiece(9) = false, want true")
	}
	if b.HasPiece(10) {
		t.Error("HasPiece(10) = true, ma il torrent ha solo 10 pezzi")
	}
	if b.SetPiece(10) {
		t.Error("SetPiece(10) = true, ma il torrent ha solo 10 pezzi")
	}
}
