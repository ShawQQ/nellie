package peer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// frame costruisce i byte di un messaggio con payload corto: length prefix, id e payload.
func frame(id byte, payload ...byte) []byte {
	return append([]byte{0, 0, 0, byte(1 + len(payload)), id}, payload...)
}

// sampleMessages ritorna un messaggio per ogni tipo, con i byte attesi sul filo.
func sampleMessages() []struct {
	name string
	msg  *Message
	want []byte
} {
	return []struct {
		name string
		msg  *Message
		want []byte
	}{
		{"keep-alive", NewKeepAlive(), []byte{0, 0, 0, 0}},
		{"choke", NewChokeMessage(), frame(0)},
		{"unchoke", NewUnchokeMessage(), frame(1)},
		{"interested", NewInterestedMessage(), frame(2)},
		{"not interested", NewNotInterestedMessage(), frame(3)},
		{"have", NewHaveMessage(7), frame(4, 0, 0, 0, 7)},
		{"bitfield", NewBitfieldMessage(&Bitfield{Bits: []byte{0xA0, 0x80}, NumPieces: 9}), frame(5, 0xA0, 0x80)},
		{"request", NewRequestMessage(&BlockRequest{Index: 1, Begin: 16384, Lenght: 16384}),
			frame(6, 0, 0, 0, 1, 0, 0, 0x40, 0, 0, 0, 0x40, 0)},
		{"piece", NewPieceMessage(&Block{Index: 3, Begin: 4, Data: []byte("hi")}),
			frame(7, 0, 0, 0, 3, 0, 0, 0, 4, 'h', 'i')},
		{"cancel", NewCancelMessage(&BlockRequest{Index: 2, Begin: 0, Lenght: 5}),
			frame(8, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 5)},
		{"id sconosciuto (estensione)", NewMessage(20, []byte{1, 2}), frame(20, 1, 2)},
	}
}

func TestMessageIDString(t *testing.T) {
	tests := map[MessageID]string{
		MsgChoke:         "choke",
		MsgUnchoke:       "unchoke",
		MsgInterested:    "interested",
		MsgNotInterested: "not interested",
		MsgHave:          "have",
		MsgBitfield:      "bitfield",
		MsgRequest:       "request",
		MsgPiece:         "piece",
		MsgCancel:        "cancel",
	}
	for id, want := range tests {
		if got := id.String(); got != want {
			t.Errorf("MessageID(%d).String() = %q, want %q", uint8(id), got, want)
		}
	}
}

func TestMessageIDPayloadLenght(t *testing.T) {
	tests := []struct {
		id   MessageID
		want int
	}{
		{MsgChoke, 0},
		{MsgUnchoke, 0},
		{MsgInterested, 0},
		{MsgNotInterested, 0},
		{MsgHave, 4},
		{MsgRequest, 12},
		{MsgCancel, 12},
		{MsgBitfield, -1}, // dipende dal numero di pezzi
		{MsgPiece, -1},    // 8 byte di header più i dati
		{MessageID(20), -1},
		{MessageID(255), -1},
	}
	for _, tt := range tests {
		if got := tt.id.PayloadLenght(); got != tt.want {
			t.Errorf("%s.PayloadLenght() = %d, want %d", tt.id, got, tt.want)
		}
	}
}

func TestMessageMarshal(t *testing.T) {
	for _, tt := range sampleMessages() {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.msg.Marshal()
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !bytes.Equal(got, tt.want) {
				t.Errorf("Marshal() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessageMarshalLengthPrefixIsBigEndian(t *testing.T) {
	// payload da 300 byte: il length prefix (301) non sta in un solo byte
	m := NewMessage(MsgBitfield, make([]byte, 300))

	got, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if prefix := binary.BigEndian.Uint32(got[:4]); prefix != 301 {
		t.Errorf("length prefix = %d, want 301", prefix)
	}
	if len(got) != 4+301 {
		t.Errorf("len(Marshal()) = %d, want %d", len(got), 4+301)
	}
}

func TestMessageRoundTrip(t *testing.T) {
	for _, tt := range sampleMessages() {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := tt.msg.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			if prefix := binary.BigEndian.Uint32(raw[:4]); int(prefix) != len(raw)-4 {
				t.Fatalf("length prefix = %d, but %d bytes follow", prefix, len(raw)-4)
			}

			got, err := ParseMessage(raw[4:])
			if err != nil {
				t.Fatalf("ParseMessage error: %v", err)
			}
			if got.KeepAlive != tt.msg.KeepAlive || got.ID != tt.msg.ID || !bytes.Equal(got.Payload, tt.msg.Payload) {
				t.Errorf("round trip = %+v, want %+v", got, tt.msg)
			}
		})
	}
}

func TestMessageValidate(t *testing.T) {
	tests := []struct {
		name    string
		msg     *Message
		wantErr bool
	}{
		{"keep-alive", NewKeepAlive(), false},
		{"keep-alive con id", &Message{KeepAlive: true, ID: MsgHave}, true},
		{"keep-alive con payload", &Message{KeepAlive: true, Payload: []byte{1}}, true},

		{"choke", NewChokeMessage(), false},
		{"choke con payload", NewMessage(MsgChoke, []byte{1}), true},
		{"unchoke con payload", NewMessage(MsgUnchoke, []byte{1}), true},
		{"interested con payload", NewMessage(MsgInterested, []byte{1}), true},
		{"not interested con payload", NewMessage(MsgNotInterested, []byte{1}), true},

		{"have", NewMessage(MsgHave, make([]byte, 4)), false},
		{"have troppo corto", NewMessage(MsgHave, make([]byte, 3)), true},
		{"have troppo lungo", NewMessage(MsgHave, make([]byte, 5)), true},

		{"request", NewMessage(MsgRequest, make([]byte, 12)), false},
		{"request troppo corta", NewMessage(MsgRequest, make([]byte, 11)), true},
		{"request troppo lunga", NewMessage(MsgRequest, make([]byte, 13)), true},
		{"cancel", NewMessage(MsgCancel, make([]byte, 12)), false},
		{"cancel troppo corta", NewMessage(MsgCancel, make([]byte, 11)), true},

		{"piece con dati", NewMessage(MsgPiece, make([]byte, 8+16384)), false},
		{"piece senza dati", NewMessage(MsgPiece, make([]byte, 8)), false},
		{"piece senza header completo", NewMessage(MsgPiece, make([]byte, 7)), true},

		{"bitfield vuoto", NewMessage(MsgBitfield, nil), false},
		{"bitfield qualunque lunghezza", NewMessage(MsgBitfield, make([]byte, 379)), false},
		{"id sconosciuto", NewMessage(20, make([]byte, 100)), false},

		// il limite riguarda id + payload
		{"al limite massimo", NewMessage(MsgBitfield, make([]byte, MaxMessageLenght-1)), false},
		{"oltre il limite massimo", NewMessage(MsgBitfield, make([]byte, MaxMessageLenght)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.msg.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				var me *MessageError
				if !errors.As(err, &me) {
					t.Errorf("error type = %T, want *MessageError", err)
				}
			}
		})
	}
}

func TestMessageMarshalRejectsInvalid(t *testing.T) {
	m := NewMessage(MsgChoke, []byte{1}) // choke non ha payload

	got, err := m.Marshal()

	if err == nil {
		t.Fatalf("Marshal() = %v, want an error", got)
	}
	if got != nil {
		t.Errorf("Marshal() returned bytes together with an error: %v", got)
	}
}

func TestParseMessage(t *testing.T) {
	tests := []struct {
		name    string
		body    []byte
		wantKA  bool
		wantID  MessageID
		wantLen int
		wantErr bool
	}{
		{name: "body vuoto è un keep-alive", body: nil, wantKA: true},
		{name: "choke", body: []byte{0}, wantID: MsgChoke},
		{name: "have", body: []byte{4, 0, 0, 0, 9}, wantID: MsgHave, wantLen: 4},
		{name: "piece senza dati", body: append([]byte{7}, make([]byte, 8)...), wantID: MsgPiece, wantLen: 8},
		{name: "id sconosciuto accettato", body: []byte{20, 1, 2, 3}, wantID: 20, wantLen: 3},
		{name: "choke con payload", body: []byte{0, 9}, wantErr: true},
		{name: "have troppo corto", body: []byte{4, 0, 0}, wantErr: true},
		{name: "piece troppo corto", body: []byte{7, 0, 0, 0, 0}, wantErr: true},
		{name: "oltre il limite", body: append([]byte{byte(MsgBitfield)}, make([]byte, MaxMessageLenght)...), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := ParseMessage(tt.body)
			if tt.wantErr {
				var me *MessageError
				if !errors.As(err, &me) {
					t.Fatalf("error = %v (%T), want *MessageError", err, err)
				}
				if m != nil {
					t.Errorf("message returned together with an error: %+v", m)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if m.KeepAlive != tt.wantKA || m.ID != tt.wantID || len(m.Payload) != tt.wantLen {
				t.Errorf("ParseMessage() = %+v, want keepAlive=%v id=%v payload=%d byte", m, tt.wantKA, tt.wantID, tt.wantLen)
			}
		})
	}
}

func TestMessageConversions(t *testing.T) {
	t.Run("ToHave", func(t *testing.T) {
		if got := NewHaveMessage(123456).ToHave(); got != 123456 {
			t.Errorf("ToHave() = %d, want 123456", got)
		}
		if got := NewHaveMessage(1<<32 - 1).ToHave(); got != 1<<32-1 {
			t.Errorf("ToHave() = %d, want max uint32", got)
		}
	})

	t.Run("ToBitfield copia il payload", func(t *testing.T) {
		m := NewMessage(MsgBitfield, []byte{0xFF, 0x80})

		b := m.ToBitfield()

		if b.NumPieces != 16 {
			t.Errorf("NumPieces = %d, want 16 (byte * 8 finché non si conosce il torrent)", b.NumPieces)
		}
		if !bytes.Equal(b.Bits, []byte{0xFF, 0x80}) {
			t.Errorf("Bits = %v", b.Bits)
		}
		b.Bits[0] = 0
		if m.Payload[0] != 0xFF {
			t.Error("modificare il bitfield ha cambiato il payload del messaggio")
		}
	})

	t.Run("ToRequest", func(t *testing.T) {
		want := BlockRequest{Index: 5, Begin: 32768, Lenght: 16384}

		got, err := NewRequestMessage(&want).ToRequest()

		if err != nil || *got != want {
			t.Errorf("ToRequest() = %+v, %v, want %+v", got, err, want)
		}
	})
	t.Run("ToRequest con payload di dimensione errata", func(t *testing.T) {
		if _, err := NewMessage(MsgRequest, make([]byte, 11)).ToRequest(); err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("ToBlock", func(t *testing.T) {
		want := Block{Index: 9, Begin: 16384, Data: []byte("data")}

		got, err := NewPieceMessage(&want).ToBlock()

		if err != nil || got.Index != want.Index || got.Begin != want.Begin || !bytes.Equal(got.Data, want.Data) {
			t.Errorf("ToBlock() = %+v, %v, want %+v", got, err, want)
		}
	})
	t.Run("ToBlock con payload troppo corto", func(t *testing.T) {
		if _, err := NewMessage(MsgPiece, make([]byte, 7)).ToBlock(); err == nil {
			t.Error("expected an error")
		}
	})
}
