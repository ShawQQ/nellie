package bencode

import (
	"math"
	"testing"
)

func TestWriterBasics(t *testing.T) {
	w := newWriter()
	w.begin()
	if w.pos() != 0 || len(w.bytes()) != 0 {
		t.Fatalf("writer nuovo non vuoto: pos=%d bytes=%q", w.pos(), w.bytes())
	}

	w.writeByte('i')
	w.writeInt(-42)
	w.writeString("ab")

	if got := string(w.bytes()); got != "i-42ab" {
		t.Errorf("bytes() = %q, want %q", got, "i-42ab")
	}
	if w.pos() != 6 {
		t.Errorf("pos() = %d, want 6", w.pos())
	}
}

func TestWriterZeroValueIsUsable(t *testing.T) {
	var w writer // senza newWriter e senza begin
	w.writeString("abc")
	if got := string(w.bytes()); got != "abc" || w.pos() != 3 {
		t.Errorf("bytes() = %q pos() = %d, want \"abc\" e 3", got, w.pos())
	}
}

func TestWriterWriteString(t *testing.T) {
	w := newWriter()
	w.writeString("")
	if w.pos() != 0 {
		t.Errorf("pos() = %d dopo una stringa vuota, want 0", w.pos())
	}
	w.writeString("\x00\xff\x01") // byte arbitrari, non solo UTF-8
	w.writeString("àè")           // 4 byte, non 2 rune
	if want := "\x00\xff\x01àè"; string(w.bytes()) != want || w.pos() != 7 {
		t.Errorf("bytes() = %q pos() = %d, want %q e 7", w.bytes(), w.pos(), want)
	}
}

func TestWriterWriteInt(t *testing.T) {
	for n, want := range map[int64]string{
		0:             "0",
		7:             "7",
		-7:            "-7",
		1234567890:    "1234567890",
		math.MaxInt64: "9223372036854775807",
		math.MinInt64: "-9223372036854775808", // 20 byte: il caso più lungo, deve entrare in scratch
	} {
		w := newWriter()
		w.writeInt(n)
		if got := string(w.bytes()); got != want {
			t.Errorf("writeInt(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestWriterWriteIntSequence(t *testing.T) {
	// lo scratch è condiviso tra le chiamate: una scrittura non deve inquinare la successiva
	w := newWriter()
	w.writeInt(math.MinInt64)
	w.writeByte(',')
	w.writeInt(1)
	w.writeByte(',')
	w.writeInt(-23)
	if got, want := string(w.bytes()), "-9223372036854775808,1,-23"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWriterBeginResets(t *testing.T) {
	w := newWriter()
	w.writeString("un contenuto abbastanza lungo")
	w.begin()
	if w.pos() != 0 || len(w.bytes()) != 0 {
		t.Fatalf("dopo begin: pos=%d bytes=%q, want vuoto", w.pos(), w.bytes())
	}

	// una scrittura più corta non deve lasciare residui di quella precedente
	w.writeString("xy")
	if got := string(w.bytes()); got != "xy" || w.pos() != 2 {
		t.Errorf("bytes() = %q pos() = %d, want \"xy\" e 2", got, w.pos())
	}
}

func TestWriterBeginReusesBuffer(t *testing.T) {
	w := newWriter()
	w.writeString(string(make([]byte, 10_000)))
	capBefore := w.buf.Cap()

	w.begin()
	if w.buf.Cap() != capBefore {
		t.Errorf("cap = %d dopo begin, want %d: il buffer va riutilizzato", w.buf.Cap(), capBefore)
	}
}

func TestWriterWriteIntDoesNotAllocate(t *testing.T) {
	w := newWriter()
	w.writeString(string(make([]byte, 64))) // porta il buffer alla capacità necessaria
	allocs := testing.AllocsPerRun(100, func() {
		w.begin()
		w.writeInt(math.MinInt64)
		w.writeByte(':')
		w.writeInt(12345)
	})
	if allocs != 0 {
		t.Errorf("allocazioni per scrittura = %v, want 0", allocs)
	}
}
