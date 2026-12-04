package bencode

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

// failingWriter accetta limit byte e poi fallisce con err.
type failingWriter struct {
	limit int
	err   error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if len(p) > f.limit {
		n := f.limit
		f.limit = 0
		return n, f.err
	}
	f.limit -= len(p)
	return len(p), nil
}

// flakyWriter fallisce alla prima Write e poi funziona: distingue un Encoder
// che ricorda l'errore da uno che si limita a incontrarlo di nuovo.
type flakyWriter struct {
	err    error
	failed bool
	data   bytes.Buffer
}

func (f *flakyWriter) Write(p []byte) (int, error) {
	if !f.failed {
		f.failed = true
		return 0, f.err
	}
	return f.data.Write(p)
}

// recordingWriter registra ogni chiamata a Write.
type recordingWriter struct {
	writes int
	data   bytes.Buffer
}

func (r *recordingWriter) Write(p []byte) (int, error) {
	r.writes++
	return r.data.Write(p)
}

// encodeAll codifica values con un nuovo Encoder su un bytes.Buffer; mod, se
// non nil, ne modifica la configurazione.
func encodeAll(t *testing.T, mod func(*Encoder), values ...BencodeValue) (string, error) {
	t.Helper()
	var out bytes.Buffer
	e := NewEncoder(&out)
	if mod != nil {
		mod(e)
	}
	err := e.Encode(values)
	return out.String(), err
}

func maxDepth(n int) func(*Encoder) { return func(e *Encoder) { e.Options.MaxDepth = n } }

func encodeNestedLists(n int) BencodeValue {
	var v BencodeValue = BencodeInt(1)
	for i := 0; i < n; i++ {
		v = BencodeList[BencodeValue]{v}
	}
	return v
}

func encodeNestedDicts(n int) BencodeValue {
	var v BencodeValue = BencodeInt(1)
	for i := 0; i < n; i++ {
		v = BencodeDictionary[BencodeValue]{"a": v}
	}
	return v
}

func TestEncodeValid(t *testing.T) {
	tests := []struct {
		name string
		in   BencodeValue
		want string
	}{
		{"intero", BencodeInt(42), "i42e"},
		{"intero negativo", BencodeInt(-42), "i-42e"},
		{"zero", BencodeInt(0), "i0e"},
		{"max int64", BencodeInt(9223372036854775807), "i9223372036854775807e"},
		{"min int64", BencodeInt(-9223372036854775808), "i-9223372036854775808e"},
		{"stringa", BencodeString("spam"), "4:spam"},
		{"stringa vuota", BencodeString(""), "0:"},
		{"stringa binaria", BencodeString("\x00\xff\x01"), "3:\x00\xff\x01"},
		{"stringa multibyte", BencodeString("àèì"), "6:àèì"}, // lunghezza in byte, non in rune
		{"stringa di 10 byte", BencodeString("0123456789"), "10:0123456789"},
		{"lista vuota", BencodeList[BencodeValue]{}, "le"},
		{"lista nil", BencodeList[BencodeValue](nil), "le"},
		{"lista mista", BencodeList[BencodeValue]{BencodeString("spam"), BencodeInt(42)}, "l4:spami42ee"},
		{"liste annidate", BencodeList[BencodeValue]{BencodeList[BencodeValue]{BencodeString("")}, BencodeInt(1)}, "ll0:ei1ee"},
		{"dizionario vuoto", BencodeDictionary[BencodeValue]{}, "de"},
		{"dizionario nil", BencodeDictionary[BencodeValue](nil), "de"},
		{"chiave stringa vuota", BencodeDictionary[BencodeValue]{"": BencodeInt(1)}, "d0:i1ee"},
		{"dizionario annidato", BencodeDictionary[BencodeValue]{
			"subd": BencodeDictionary[BencodeValue]{"a": BencodeInt(1)},
			"num":  BencodeInt(3),
			"list": BencodeList[BencodeValue]{BencodeInt(1), BencodeInt(2)},
		}, "d4:listli1ei2ee3:numi3e4:subdd1:ai1eee"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := encodeAll(t, nil, tt.in)
			if err != nil || got != tt.want {
				t.Errorf("got (%q, %v), want (%q, nil)", got, err, tt.want)
			}
		})
	}
}

func TestEncodeDictionaryKeysSortedByBytes(t *testing.T) {
	// Ordine sui byte, non alfabetico: le maiuscole precedono le minuscole
	// e "a" precede "aa". Ripetuto per smascherare l'ordine casuale delle map.
	dict := BencodeDictionary[BencodeValue]{
		"b": BencodeInt(1), "aa": BencodeInt(2), "B": BencodeInt(3), "a": BencodeInt(4), "": BencodeInt(5),
	}
	want := "d0:i5e1:Bi3e1:ai4e2:aai2e1:bi1ee"
	for i := 0; i < 50; i++ {
		if got, err := encodeAll(t, nil, dict); err != nil || got != want {
			t.Fatalf("got (%q, %v), want %q", got, err, want)
		}
	}
}

func TestEncodeSharedSubstructuresAreNotCycles(t *testing.T) {
	// lo stesso valore usato più volte (un DAG) non è un ciclo e va codificato ogni volta
	x := BencodeList[BencodeValue]{BencodeInt(1)}
	got, err := encodeAll(t, nil, BencodeList[BencodeValue]{x, x})
	if err != nil || got != "lli1eeli1eee" {
		t.Errorf("got (%q, %v), want lli1eeli1eee", got, err)
	}

	// 10 livelli con due riferimenti allo stesso livello inferiore: 2^12-2 byte
	var v BencodeValue = BencodeList[BencodeValue]{}
	for i := 0; i < 10; i++ {
		v = BencodeList[BencodeValue]{v, v}
	}
	if got, err := encodeAll(t, nil, v); err != nil || len(got) != 4094 {
		t.Errorf("DAG: len = %d err = %v, want 4094 e nil", len(got), err)
	}
}

func TestEncodeSequenceAndEmpty(t *testing.T) {
	if got, err := encodeAll(t, nil, BencodeInt(1), BencodeString("foo"), BencodeList[BencodeValue]{}); err != nil || got != "i1e3:foole" {
		t.Errorf("got (%q, %v), want i1e3:foole", got, err)
	}
	if got, err := encodeAll(t, nil); err != nil || got != "" {
		t.Errorf("nessun valore: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestEncodeAppendsToStream(t *testing.T) {
	// più chiamate a Encode accodano l'output allo stream; la seconda, più
	// corta, non deve contenere residui del buffer riutilizzato
	var out bytes.Buffer
	e := NewEncoder(&out)
	for _, v := range []BencodeValue{BencodeString("una stringa piuttosto lunga"), BencodeInt(2), BencodeList[BencodeValue]{}} {
		if err := e.Encode([]BencodeValue{v}); err != nil {
			t.Fatal(err)
		}
	}
	if want := "27:una stringa piuttosto lungai2ele"; out.String() != want {
		t.Errorf("out = %q, want %q", out.String(), want)
	}
}

func TestEncodeWritesOnceOnReturn(t *testing.T) {
	// come json.Encoder: un'unica Write per chiamata a Encode, anche per output grandi
	for name, v := range map[string]BencodeValue{
		"piccolo": BencodeInt(1),
		"grande":  BencodeString(strings.Repeat("x", 100_000)),
	} {
		t.Run(name, func(t *testing.T) {
			var rec recordingWriter
			if err := NewEncoder(&rec).Encode([]BencodeValue{v, BencodeInt(2)}); err != nil {
				t.Fatal(err)
			}
			if rec.writes != 1 {
				t.Errorf("Write chiamata %d volte, want 1", rec.writes)
			}
		})
	}
}

func TestEncodeEmptyDoesNotWrite(t *testing.T) {
	var rec recordingWriter
	e := NewEncoder(&rec)
	if err := e.Encode(nil); err != nil || rec.writes != 0 {
		t.Errorf("Encode(nil): err=%v writes=%d, want nil e 0", err, rec.writes)
	}
	if err := e.Encode([]BencodeValue{}); err != nil || rec.writes != 0 {
		t.Errorf("Encode({}): err=%v writes=%d, want nil e 0", err, rec.writes)
	}
}

func TestEncodeLargeValue(t *testing.T) {
	big := BencodeString(strings.Repeat("x", 100_000))
	got, err := encodeAll(t, nil, big)
	if err != nil || got != "100000:"+strings.Repeat("x", 100_000) {
		t.Errorf("valore grande non codificato correttamente (err=%v, len=%d)", err, len(got))
	}
}

func TestEncodeNilValue(t *testing.T) {
	tests := []struct {
		name    string
		in      BencodeValue
		wantPos int
	}{
		{"nil al top level", nil, 0},
		{"nil in lista", BencodeList[BencodeValue]{BencodeInt(1), nil}, 4},                                 // "li1e"
		{"nil in dizionario", BencodeDictionary[BencodeValue]{"a": nil}, 4},                                // "d1:a"
		{"nil annidato", BencodeList[BencodeValue]{BencodeList[BencodeValue]{BencodeString("x"), nil}}, 5}, // "ll1:x"
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := encodeAll(t, nil, tt.in)
			var ee *BencodeEncodeError
			if !errors.As(err, &ee) {
				t.Fatalf("err = %v, want *BencodeEncodeError", err)
			}
			if ee.Pos != tt.wantPos {
				t.Errorf("Pos = %d, want %d", ee.Pos, tt.wantPos)
			}
		})
	}
}

func TestEncodePosIsPerCall(t *testing.T) {
	// la posizione nell'errore riguarda solo la chiamata a Encode, non lo stream
	e := NewEncoder(io.Discard)
	if err := e.Encode([]BencodeValue{BencodeString("a long first value")}); err != nil {
		t.Fatal(err)
	}
	err := e.Encode([]BencodeValue{BencodeList[BencodeValue]{nil}}) // "l" poi il nil
	var ee *BencodeEncodeError
	if !errors.As(err, &ee) || ee.Pos != 1 {
		t.Errorf("err = %v, want *BencodeEncodeError con Pos 1", err)
	}
}

func TestEncodeMaxDepth(t *testing.T) {
	builders := map[string]func(int) BencodeValue{
		"liste":     encodeNestedLists,
		"dizionari": encodeNestedDicts,
	}
	for name, nested := range builders {
		t.Run(name, func(t *testing.T) {
			var ee *BencodeEncodeError
			if _, err := encodeAll(t, maxDepth(3), nested(3)); err != nil {
				t.Errorf("al limite: %v", err)
			}
			if _, err := encodeAll(t, maxDepth(3), nested(4)); !errors.As(err, &ee) {
				t.Errorf("oltre il limite: err = %v, want *BencodeEncodeError", err)
			}
			if _, err := encodeAll(t, nil, nested(100)); err != nil {
				t.Errorf("default 100: %v", err)
			}
			if _, err := encodeAll(t, nil, nested(101)); !errors.As(err, &ee) {
				t.Errorf("default 101: err = %v, want *BencodeEncodeError", err)
			}
			if _, err := encodeAll(t, maxDepth(-1), nested(1000)); err != nil {
				t.Errorf("senza limite: %v", err)
			}
		})
	}

	// fratelli: la profondità deve tornare indietro con leave()
	siblings := BencodeList[BencodeValue]{}
	for i := 0; i < 5; i++ {
		siblings = append(siblings, BencodeList[BencodeValue]{}, BencodeDictionary[BencodeValue]{})
	}
	if _, err := encodeAll(t, maxDepth(2), siblings); err != nil {
		t.Errorf("fratelli: %v", err)
	}

	// la profondità riparte da zero a ogni chiamata a Encode
	var out bytes.Buffer
	e := NewEncoder(&out)
	e.Options.MaxDepth = 2
	for i := 0; i < 3; i++ {
		if err := e.Encode([]BencodeValue{encodeNestedLists(2)}); err != nil {
			t.Fatalf("chiamata %d: %v", i, err)
		}
	}
}

func TestEncodeMaxDepthZeroValueUsesDefault(t *testing.T) {
	// EncoderOptions{} deve proteggere comunque dai cicli
	cyclic := BencodeList[BencodeValue]{nil}
	cyclic[0] = cyclic
	var ee *BencodeEncodeError
	if _, err := encodeAll(t, func(e *Encoder) { e.Options = EncoderOptions{} }, cyclic); !errors.As(err, &ee) {
		t.Errorf("err = %v, want *BencodeEncodeError", err)
	}
}

func TestEncodeCyclicStructureTerminates(t *testing.T) {
	list := BencodeList[BencodeValue]{nil}
	list[0] = list
	dict := BencodeDictionary[BencodeValue]{}
	dict["a"] = dict

	for name, v := range map[string]BencodeValue{"lista": list, "dizionario": dict} {
		_, err := encodeAll(t, nil, v)
		var ee *BencodeEncodeError
		if !errors.As(err, &ee) {
			t.Errorf("%s ciclica: err = %v, want *BencodeEncodeError", name, err)
		}
	}
}

func TestEncodeFailureWritesNothing(t *testing.T) {
	// un errore di codifica non lascia output parziale, nemmeno quando i valori
	// precedenti sono molto più grandi di qualsiasi buffer
	big := BencodeString(strings.Repeat("x", 100_000))
	cyclic := BencodeList[BencodeValue]{nil}
	cyclic[0] = cyclic
	tests := map[string][]BencodeValue{
		"nil":        {big, BencodeInt(1), BencodeList[BencodeValue]{nil}},
		"profondità": {big, encodeNestedLists(3)},
		"ciclo":      {big, cyclic},
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			var rec recordingWriter
			e := NewEncoder(&rec)
			e.Options.MaxDepth = 2
			err := e.Encode(data)
			var ee *BencodeEncodeError
			if !errors.As(err, &ee) {
				t.Fatalf("err = %v, want *BencodeEncodeError", err)
			}
			if rec.writes != 0 || rec.data.Len() != 0 {
				t.Errorf("scritti %d byte in %d Write, want nulla", rec.data.Len(), rec.writes)
			}
		})
	}
}

func TestEncodeErrorIsSticky(t *testing.T) {
	// come il Decoder: dopo un errore le chiamate successive ritornano lo
	// stesso errore e non scrivono nulla
	var rec recordingWriter
	e := NewEncoder(&rec)

	if err := e.Encode([]BencodeValue{BencodeInt(1)}); err != nil {
		t.Fatal(err)
	}
	err1 := e.Encode([]BencodeValue{BencodeInt(2), nil})
	if err1 == nil {
		t.Fatal("atteso errore")
	}
	if err2 := e.Encode([]BencodeValue{BencodeInt(3)}); err2 != err1 {
		t.Errorf("secondo Encode = %v, want %v", err2, err1)
	}
	if rec.data.String() != "i1e" {
		t.Errorf("out = %q, want solo i1e (la chiamata riuscita prima dell'errore)", rec.data.String())
	}
}

func TestEncodeWriteErrors(t *testing.T) {
	boom := errors.New("boom")

	t.Run("errore di scrittura", func(t *testing.T) {
		e := NewEncoder(&failingWriter{limit: 0, err: boom})
		err := e.Encode([]BencodeValue{BencodeInt(1)})
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want boom", err)
		}
		var ee *BencodeEncodeError
		if errors.As(err, &ee) {
			t.Errorf("un errore di I/O va ritornato così com'è, non come %T", ee)
		}
	})
	t.Run("errore su valore grande", func(t *testing.T) {
		e := NewEncoder(&failingWriter{limit: 10, err: boom})
		err := e.Encode([]BencodeValue{BencodeString(strings.Repeat("x", 100_000))})
		if !errors.Is(err, boom) {
			t.Errorf("err = %v, want boom", err)
		}
	})
	t.Run("l'errore di scrittura è sticky", func(t *testing.T) {
		// dopo il primo errore il writer funzionerebbe di nuovo, ma l'Encoder
		// non deve più scrivere: lo stream è in uno stato incerto
		fw := &flakyWriter{err: boom}
		e := NewEncoder(fw)
		err1 := e.Encode([]BencodeValue{BencodeInt(1)})
		if !errors.Is(err1, boom) {
			t.Fatalf("err = %v, want boom", err1)
		}
		if err2 := e.Encode([]BencodeValue{BencodeInt(2)}); err2 != err1 {
			t.Errorf("secondo Encode = %v, want %v", err2, err1)
		}
		if fw.data.Len() != 0 {
			t.Errorf("scritto %q dopo l'errore, want nulla", fw.data.String())
		}
	})
}

func TestEncodeErrorType(t *testing.T) {
	err := &BencodeEncodeError{Pos: 3, Msg: "boom"}
	if got, want := err.Error(), "Bencode encode error: boom at position 3"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestMarshal(t *testing.T) {
	t.Run("valori in sequenza", func(t *testing.T) {
		out, err := Marshal([]BencodeValue{BencodeInt(1), BencodeString("foo"), BencodeList[BencodeValue]{}})
		if err != nil || string(out) != "i1e3:foole" {
			t.Errorf("got (%q, %v), want (\"i1e3:foole\", nil)", out, err)
		}
	})
	t.Run("nessun valore", func(t *testing.T) {
		out, err := Marshal(nil)
		if err != nil || len(out) != 0 {
			t.Errorf("got (%q, %v), want (vuoto, nil)", out, err)
		}
	})
	t.Run("errore: nessun output", func(t *testing.T) {
		out, err := Marshal([]BencodeValue{BencodeInt(1), BencodeList[BencodeValue]{nil}})
		var ee *BencodeEncodeError
		if !errors.As(err, &ee) {
			t.Fatalf("err = %v, want *BencodeEncodeError", err)
		}
		if out != nil {
			t.Errorf("output = %q, want nil", out)
		}
	})
	t.Run("usa il limite di profondità di default", func(t *testing.T) {
		if _, err := Marshal([]BencodeValue{encodeNestedLists(100)}); err != nil {
			t.Errorf("100 livelli: %v", err)
		}
		var ee *BencodeEncodeError
		if _, err := Marshal([]BencodeValue{encodeNestedLists(101)}); !errors.As(err, &ee) {
			t.Errorf("101 livelli: err = %v, want *BencodeEncodeError", err)
		}
	})
	t.Run("uguale all'output dell'Encoder", func(t *testing.T) {
		v := BencodeDictionary[BencodeValue]{"a": BencodeList[BencodeValue]{BencodeInt(1), BencodeString("x")}, "b": BencodeInt(-3)}
		want, _ := encodeAll(t, nil, v)
		got, err := Marshal([]BencodeValue{v})
		if err != nil || string(got) != want {
			t.Errorf("Marshal = (%q, %v), Encoder = %q", got, err, want)
		}
	})
	t.Run("risultati indipendenti", func(t *testing.T) {
		a, _ := Marshal([]BencodeValue{BencodeString("aaa")})
		b, _ := Marshal([]BencodeValue{BencodeString("bbb")})
		if string(a) != "3:aaa" || string(b) != "3:bbb" {
			t.Errorf("risultati sovrapposti: %q, %q", a, b)
		}
	})
}

// Round-trip: decode(encode(v)) == v.
func TestRoundTrip(t *testing.T) {
	values := []BencodeValue{
		BencodeInt(-7),
		BencodeString("\x00binary\xff"),
		BencodeList[BencodeValue]{BencodeList[BencodeValue]{}, BencodeDictionary[BencodeValue]{}, BencodeString("")},
		BencodeDictionary[BencodeValue]{
			"announce": BencodeString("http://t/"),
			"info": BencodeDictionary[BencodeValue]{
				"length": BencodeInt(1 << 40),
				"name":   BencodeString("file"),
				"files":  BencodeList[BencodeValue]{BencodeInt(1), BencodeInt(2)},
			},
		},
	}
	out, err := Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDecoder(bytes.NewReader(out))
	for i, want := range values {
		got, err := d.Decode()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("valore %d: got (%#v, %v), want %#v", i, got, err, want)
		}
	}
	if _, err := d.Decode(); err != io.EOF {
		t.Errorf("Decode finale = %v, want io.EOF", err)
	}
}

// Proprietà: ogni input che il decoder strict accetta per intero viene
// ri-codificato negli stessi identici byte (la codifica è canonica).
// Serve, ad esempio, a preservare l'info-hash di un .torrent.
func FuzzRoundTrip(f *testing.F) {
	for _, s := range []string{"i42e", "4:spam", "le", "de", "d3:cow3:moo4:spam4:eggse", "i1e3:foolede", "d1:ali1eee"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := NewDecoder(bytes.NewReader(data))
		var values []BencodeValue
		for {
			v, err := d.Decode()
			if err == io.EOF {
				break
			}
			if err != nil {
				return // input non valido: non c'è nulla da verificare
			}
			values = append(values, v)
		}
		out, err := Marshal(values)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if !bytes.Equal(out, data) {
			t.Fatalf("round-trip diverso:\n in: %q\nout: %q", data, out)
		}
	})
}
