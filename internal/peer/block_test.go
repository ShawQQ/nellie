package peer

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

func TestBlockRequestMarshal(t *testing.T) {
	tests := []struct {
		name string
		req  BlockRequest
		want []byte
	}{
		{"zeri", BlockRequest{}, make([]byte, 12)},
		{"valori tipici", BlockRequest{Index: 1, Begin: 16384, Length: 16384}, []byte{0, 0, 0, 1, 0, 0, 0x40, 0, 0, 0, 0x40, 0}},
		{"ordine dei campi", BlockRequest{Index: 0x01020304, Begin: 0x05060708, Length: 0x090A0B0C},
			[]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}},
		{"massimi", BlockRequest{Index: math.MaxUint32, Begin: math.MaxUint32, Length: math.MaxUint32},
			bytes.Repeat([]byte{0xFF}, 12)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.req.Marshal(); !bytes.Equal(got, tt.want) {
				t.Errorf("Marshal() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBlockRequestRoundTrip(t *testing.T) {
	for _, want := range []BlockRequest{
		{},
		{Index: 1, Begin: 16384, Length: 16384},
		{Index: math.MaxUint32, Begin: math.MaxUint32, Length: math.MaxUint32},
	} {
		got, err := ParseBlockRequest(want.Marshal())
		if err != nil || *got != want {
			t.Errorf("round trip di %+v = %+v, %v", want, got, err)
		}
	}
}

func TestParseBlockRequestWrongSize(t *testing.T) {
	for _, size := range []int{0, 1, 11, 13, 100} {
		got, err := ParseBlockRequest(make([]byte, size))

		var me *MessageError
		if !errors.As(err, &me) {
			t.Errorf("size %d: error = %v (%T), want *MessageError", size, err, err)
		}
		if got != nil {
			t.Errorf("size %d: returned %+v together with an error", size, got)
		}
	}
}

func TestBlockMarshal(t *testing.T) {
	tests := []struct {
		name  string
		block Block
		want  []byte
	}{
		{"senza dati", Block{Index: 1, Begin: 2}, []byte{0, 0, 0, 1, 0, 0, 0, 2}},
		{"con dati", Block{Index: 3, Begin: 4, Data: []byte("hi")}, []byte{0, 0, 0, 3, 0, 0, 0, 4, 'h', 'i'}},
		{"ordine dei campi", Block{Index: 0x01020304, Begin: 0x05060708, Data: []byte{9, 10, 11, 12, 13}},
			[]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}},
		{"dati più lunghi dell'header", Block{Index: 7, Begin: 16384, Data: bytes.Repeat([]byte{0xAB}, 100)},
			append([]byte{0, 0, 0, 7, 0, 0, 0x40, 0}, bytes.Repeat([]byte{0xAB}, 100)...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.block.Marshal(); !bytes.Equal(got, tt.want) {
				t.Errorf("Marshal() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBlockMarshalDoesNotModifyData(t *testing.T) {
	data := []byte{1, 2, 3, 4, 5, 6}
	b := Block{Index: 1, Begin: 2, Data: data}

	b.Marshal()

	if !bytes.Equal(data, []byte{1, 2, 3, 4, 5, 6}) {
		t.Errorf("Marshal ha modificato i dati del blocco: %v", data)
	}
}

func TestBlockRoundTrip(t *testing.T) {
	for _, want := range []Block{
		{Index: 0, Begin: 0},
		{Index: 5, Begin: 16384, Data: []byte("hello world")},
		{Index: math.MaxUint32, Begin: math.MaxUint32, Data: bytes.Repeat([]byte{0xFF}, 16384)},
	} {
		got, err := ParseBlock(want.Marshal())
		if err != nil {
			t.Fatalf("ParseBlock error: %v", err)
		}
		if got.Index != want.Index || got.Begin != want.Begin || !bytes.Equal(got.Data, want.Data) {
			t.Errorf("round trip di %+v = %+v", want, got)
		}
	}
}

func TestParseBlockTooShort(t *testing.T) {
	for size := 0; size < blockHeaderLen; size++ {
		got, err := ParseBlock(make([]byte, size))

		var me *MessageError
		if !errors.As(err, &me) {
			t.Errorf("size %d: error = %v (%T), want *MessageError", size, err, err)
		}
		if got != nil {
			t.Errorf("size %d: returned %+v together with an error", size, got)
		}
	}
}

func TestParseBlockSharesPayloadMemory(t *testing.T) {
	// comportamento documentato: i dati non vengono copiati, per non duplicare 16 KiB per blocco
	payload := []byte{0, 0, 0, 1, 0, 0, 0, 2, 'a', 'b'}

	b, err := ParseBlock(payload)
	if err != nil {
		t.Fatal(err)
	}
	payload[8] = 'X'

	if b.Data[0] != 'X' {
		t.Error("Data dovrebbe condividere la memoria con il payload")
	}
}
