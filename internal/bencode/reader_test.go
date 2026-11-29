package bencode

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestReaderHasMore(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name    string
		src     io.Reader
		want    bool
		wantErr error
	}{
		{"dati disponibili", strings.NewReader("x"), true, nil},
		{"stream vuoto", strings.NewReader(""), false, nil},
		{"errore di lettura", iotest.ErrReader(boom), false, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newReader(tt.src).hasMore()
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("hasMore() = (%v, %v), want (%v, %v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestReaderHasMoreDoesNotConsume(t *testing.T) {
	r := newReader(strings.NewReader("ab"))
	for i := 0; i < 3; i++ {
		if ok, _ := r.hasMore(); !ok {
			t.Fatal("hasMore() = false, want true")
		}
	}
	if r.pos != 0 {
		t.Errorf("pos = %d, want 0", r.pos)
	}
}

func TestReaderPeekAndConsume(t *testing.T) {
	r := newReader(strings.NewReader("ab"))

	for i := 0; i < 2; i++ { // peek è idempotente
		c, err := r.peek()
		if err != nil || c != 'a' {
			t.Fatalf("peek() = (%q, %v), want ('a', nil)", c, err)
		}
	}
	if r.pos != 0 {
		t.Errorf("pos dopo peek = %d, want 0", r.pos)
	}

	r.consume()
	if r.pos != 1 {
		t.Errorf("pos dopo consume = %d, want 1", r.pos)
	}
	if c, _ := r.peek(); c != 'b' {
		t.Errorf("peek() dopo consume = %q, want 'b'", c)
	}

	r.consume()
	if _, err := r.peek(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("peek() a fine stream: err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestReaderReadUntil(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		until   byte
		max     int
		want    string
		wantPos int64
		wantErr error
	}{
		{"caso base", "42erest", 'e', 20, "42", 3, nil},
		{"input che termina col delimitatore", "42e", 'e', 20, "42", 3, nil},
		{"delimitatore subito", "e", 'e', 20, "", 1, nil},
		{"lunghezza esattamente max", "12345e", 'e', 5, "12345", 6, nil},
		{"un byte oltre max", "123456e", 'e', 5, "", 0, io.ErrShortBuffer},
		{"nessun delimitatore, input lungo", strings.Repeat("1", 100), 'e', 5, "", 0, io.ErrShortBuffer},
		{"troncato prima del delimitatore", "123", 'e', 20, "", 0, io.ErrUnexpectedEOF},
		{"input vuoto", "", 'e', 20, "", 0, io.ErrUnexpectedEOF},
		{"altro delimitatore", "5:hello", ':', 20, "5", 2, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newReader(strings.NewReader(tt.input))
			got, err := r.readUntil(tt.until, tt.max)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if string(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if r.pos != tt.wantPos {
				t.Errorf("pos = %d, want %d", r.pos, tt.wantPos)
			}
		})
	}
}

func TestReaderReadUntilLeavesRestUnread(t *testing.T) {
	r := newReader(strings.NewReader("42erest"))
	if _, err := r.readUntil('e', 20); err != nil {
		t.Fatal(err)
	}
	got, err := r.read(4)
	if err != nil || string(got) != "rest" {
		t.Errorf("read(4) = (%q, %v), want (\"rest\", nil)", got, err)
	}
}

func TestReaderReadUntilSlowSource(t *testing.T) {
	// Una sorgente che consegna un byte per volta non deve cambiare il risultato.
	r := newReader(iotest.OneByteReader(strings.NewReader("1234e")))
	got, err := r.readUntil('e', 20)
	if err != nil || string(got) != "1234" {
		t.Errorf("readUntil() = (%q, %v), want (\"1234\", nil)", got, err)
	}
}

func TestReaderRead(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		n       int64
		want    string
		wantErr error
	}{
		{"n byte", "hello world", 5, "hello", nil},
		{"zero byte", "abc", 0, "", nil},
		{"tutto lo stream", "abc", 3, "abc", nil},
		{"byte binari", "\x00\xff\x01rest", 3, "\x00\xff\x01", nil},
		{"stream troppo corto", "abc", 5, "", io.ErrUnexpectedEOF},
		{"stream vuoto", "", 1, "", io.ErrUnexpectedEOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newReader(strings.NewReader(tt.input))
			got, err := r.read(tt.n)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil {
				if string(got) != tt.want {
					t.Errorf("got %q, want %q", got, tt.want)
				}
				if r.pos != tt.n {
					t.Errorf("pos = %d, want %d", r.pos, tt.n)
				}
			}
		})
	}
}

func TestReaderReadHugeLengthSmallInput(t *testing.T) {
	// Una lunghezza dichiarata enorme non deve causare un'allocazione enorme:
	// il buffer cresce solo con i dati realmente presenti.
	r := newReader(strings.NewReader("abc"))
	if _, err := r.read(1 << 40); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestReaderPropagatesReadErrors(t *testing.T) {
	boom := errors.New("boom")
	src := io.MultiReader(strings.NewReader("ab"), iotest.ErrReader(boom))

	r := newReader(src)
	if _, err := r.read(10); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}

func TestReaderPositionAcrossOperations(t *testing.T) {
	r := newReader(strings.NewReader("3:abci7e"))

	if _, err := r.readUntil(':', 20); err != nil { // "3:"
		t.Fatal(err)
	}
	if _, err := r.read(3); err != nil { // "abc"
		t.Fatal(err)
	}
	r.consume()                                     // 'i'
	if _, err := r.readUntil('e', 20); err != nil { // "7e"
		t.Fatal(err)
	}
	if r.pos != 8 {
		t.Errorf("pos = %d, want 8", r.pos)
	}
	if ok, err := r.hasMore(); ok || err != nil {
		t.Errorf("hasMore() = (%v, %v), want (false, nil)", ok, err)
	}
}
