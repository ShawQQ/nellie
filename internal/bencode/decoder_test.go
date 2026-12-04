package bencode

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

// decodeOne decodifica il primo valore di input. mod, se non nil, modifica il
// decoder prima della decodifica.
func decodeOne(input string, mod func(*Decoder)) (BencodeValue, error) {
	d := NewDecoder(strings.NewReader(input))
	if mod != nil {
		mod(d)
	}
	return d.Decode()
}

func TestDecodeValid(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  BencodeValue
	}{
		// interi
		{"intero", "i42e", BencodeInt(42)},
		{"intero negativo", "i-42e", BencodeInt(-42)},
		{"zero", "i0e", BencodeInt(0)},
		{"max int64", "i9223372036854775807e", BencodeInt(9223372036854775807)},
		{"min int64", "i-9223372036854775808e", BencodeInt(-9223372036854775808)},

		// stringhe
		{"stringa", "4:spam", BencodeString("spam")},
		{"stringa vuota", "0:", BencodeString("")},
		{"stringa con due punti", "3:a:b", BencodeString("a:b")},
		{"stringa che sembra bencode", "5:i42ee", BencodeString("i42ee")},
		{"stringa binaria", "3:\x00\xff\x01", BencodeString("\x00\xff\x01")},
		{"stringa lunga 10", "10:0123456789", BencodeString("0123456789")},
		{"stringa multibyte", "6:àèì", BencodeString("àèì")}, // 3 rune x 2 byte

		// liste
		{"lista vuota", "le", BencodeList[BencodeValue]{}},
		{"lista mista", "l4:spami42ee", BencodeList[BencodeValue]{BencodeString("spam"), BencodeInt(42)}},
		{"liste annidate", "ll0:ei1ee", BencodeList[BencodeValue]{
			BencodeList[BencodeValue]{BencodeString("")},
			BencodeInt(1),
		}},
		{"lista di liste vuote", "llelee", BencodeList[BencodeValue]{BencodeList[BencodeValue]{}, BencodeList[BencodeValue]{}}},

		// dizionari
		{"dizionario vuoto", "de", BencodeDictionary[BencodeValue]{}},
		{"dizionario", "d3:cow3:moo4:spam4:eggse", BencodeDictionary[BencodeValue]{
			"cow":  BencodeString("moo"),
			"spam": BencodeString("eggs"),
		}},
		{"dizionario annidato", "d4:listli1ei2ee3:numi3e4:subdd1:ai1eee", BencodeDictionary[BencodeValue]{
			"list": BencodeList[BencodeValue]{BencodeInt(1), BencodeInt(2)},
			"num":  BencodeInt(3),
			"subd": BencodeDictionary[BencodeValue]{"a": BencodeInt(1)},
		}},
		{"chiave stringa vuota", "d0:i1ee", BencodeDictionary[BencodeValue]{"": BencodeInt(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeOne(tt.input, nil)
			if err != nil {
				t.Fatalf("errore inatteso: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestDecodeSyntaxErrors(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantPos int
	}{
		// interi (modalità strict)
		{"meno zero", "i-0e", 0},
		{"zeri iniziali", "i03e", 0},
		{"zeri iniziali negativi", "i-00003e", 0},
		{"segno più", "i+5e", 0},
		{"intero vuoto", "ie", 0},
		{"solo segno", "i-e", 0},
		{"decimale", "i1.5e", 0},
		{"lettere", "iabce", 0},
		{"spazio", "i 1e", 0},
		{"overflow int64", "i9223372036854775808e", 0},
		{"underflow int64", "i-9223372036854775809e", 0},
		{"numero troppo lungo", "i123456789012345678901e", 0},

		// stringhe
		{"lunghezza con zero iniziale", "01:a", 0},
		{"lunghezza non numerica", "1a:b", 0},
		{"lunghezza overflow", "99999999999999999999:x", 0},
		{"lunghezza troppo lunga", "123456789012345678901:x", 0},

		// tipo di valore
		{"tipo sconosciuto", "x", 0},
		{"e senza apertura", "e", 0},
		{"segno meno iniziale", "-1:a", 0},
		{"due punti iniziale", ":a", 0},

		// liste: l'errore di un elemento deve propagarsi
		{"errore in lista", "li-0ee", 1},
		{"tipo sconosciuto in lista", "lxe", 1},
		{"errore in lista annidata", "lli03eee", 2},

		// dizionari
		{"chiavi fuori ordine", "d3:foo3:bar3:bar3:fooe", 11},
		{"chiavi duplicate", "d1:ai1e1:ai2ee", 7},
		{"errore nel valore", "d1:ai-0ee", 4},
		{"chiave non stringa", "di1e1:ae", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeOne(tt.input, nil)
			var se *BencodeSyntaxError
			if !errors.As(err, &se) {
				t.Fatalf("err = %v (%T), want *BencodeSyntaxError", err, err)
			}
			if got != nil {
				t.Errorf("valore = %#v, want nil in caso di errore", got)
			}
			if se.Pos != tt.wantPos {
				t.Errorf("Pos = %d, want %d (%v)", se.Pos, tt.wantPos, se)
			}
		})
	}
}

func TestDecodeTruncated(t *testing.T) {
	inputs := []string{
		"i", "i42", "4", "4:", "4:spa", "5:abc",
		"l", "li1e", "l4:spam",
		"d", "d1:a", "d1:a1:b", "d1:ai1e", "d1:a" + "l",
		"999999999999:abc", // lunghezza enorme, dati scarsi
	}
	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			got, err := decodeOne(in, nil)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
			}
			if got != nil {
				t.Errorf("valore = %#v, want nil", got)
			}
		})
	}
}

func TestDecodeEmptyInput(t *testing.T) {
	d := NewDecoder(strings.NewReader(""))
	for i := 0; i < 2; i++ {
		if v, err := d.Decode(); v != nil || err != io.EOF {
			t.Fatalf("Decode() = (%v, %v), want (nil, io.EOF)", v, err)
		}
	}
}

func TestDecodeStream(t *testing.T) {
	d := NewDecoder(strings.NewReader("i1e3:foolede"))
	want := []BencodeValue{
		BencodeInt(1),
		BencodeString("foo"),
		BencodeList[BencodeValue]{},
		BencodeDictionary[BencodeValue]{},
	}
	for i, w := range want {
		got, err := d.Decode()
		if err != nil {
			t.Fatalf("valore %d: %v", i, err)
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("valore %d: got %#v, want %#v", i, got, w)
		}
	}
	if v, err := d.Decode(); v != nil || err != io.EOF {
		t.Errorf("Decode() finale = (%v, %v), want (nil, io.EOF)", v, err)
	}
}

func TestDecodeErrorIsSticky(t *testing.T) {
	d := NewDecoder(strings.NewReader("i-0ei1e"))

	_, err1 := d.Decode()
	if err1 == nil {
		t.Fatal("primo Decode: atteso errore")
	}
	v, err2 := d.Decode()
	if v != nil || err2 != err1 {
		t.Errorf("secondo Decode = (%v, %v), want (nil, %v)", v, err2, err1)
	}
}

func TestDecodeReaderErrors(t *testing.T) {
	boom := errors.New("boom")

	t.Run("errore prima del valore", func(t *testing.T) {
		d := NewDecoder(iotest.ErrReader(boom))
		if _, err := d.Decode(); !errors.Is(err, boom) {
			t.Errorf("err = %v, want boom", err)
		}
	})
	t.Run("errore a metà valore", func(t *testing.T) {
		d := NewDecoder(io.MultiReader(strings.NewReader("l4:sp"), iotest.ErrReader(boom)))
		if _, err := d.Decode(); !errors.Is(err, boom) {
			t.Errorf("err = %v, want boom", err)
		}
	})
}

func TestDecodeSlowSource(t *testing.T) {
	const input = "d4:listli1ei-2e3:fooe3:numi3e4:subdd1:ai1eee"

	want, err := decodeOne(input, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]io.Reader{
		"un byte per volta": iotest.OneByteReader(strings.NewReader(input)),
		"half reader":       iotest.HalfReader(strings.NewReader(input)),
		"data+EOF insieme":  iotest.DataErrReader(strings.NewReader(input)),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := NewDecoder(src).Decode()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %#v, want %#v", got, want)
			}
		})
	}
}

func TestDecodeNonStrict(t *testing.T) {
	lenient := func(d *Decoder) { d.Options.LenientInts = true }

	ok := []struct {
		input string
		want  BencodeInt
	}{
		{"i-0e", 0},
		{"i03e", 3},
		{"i-00003e", -3},
		{"i+5e", 5},
	}
	for _, tt := range ok {
		t.Run(tt.input, func(t *testing.T) {
			got, err := decodeOne(tt.input, lenient)
			if err != nil || got != tt.want {
				t.Errorf("got (%v, %v), want (%v, nil)", got, err, tt.want)
			}
		})
	}

	// Anche in modalità non strict gli input privi di senso restano errori.
	for _, in := range []string{"ie", "i-e", "i1.5e", "i 1e", "iabce", "i9223372036854775808e"} {
		t.Run("errore "+in, func(t *testing.T) {
			_, err := decodeOne(in, lenient)
			var se *BencodeSyntaxError
			if !errors.As(err, &se) {
				t.Errorf("err = %v, want *BencodeSyntaxError", err)
			}
		})
	}
}

func TestDecodeMaxNumLen(t *testing.T) {
	small := func(d *Decoder) { d.Options.MaxNumLen = 3 }

	if v, err := decodeOne("i123e", small); err != nil || v != BencodeInt(123) {
		t.Errorf("i123e: got (%v, %v), want (123, nil)", v, err)
	}
	var se *BencodeSyntaxError
	if _, err := decodeOne("i1234e", small); !errors.As(err, &se) {
		t.Errorf("i1234e: err = %v, want *BencodeSyntaxError", err)
	}
	if _, err := decodeOne("1234:abc", small); !errors.As(err, &se) {
		t.Errorf("1234:abc: err = %v, want *BencodeSyntaxError", err)
	}
}

func nestedLists(n int) string { return strings.Repeat("l", n) + strings.Repeat("e", n) }

func nestedDicts(n int) string {
	return strings.Repeat("d1:a", n) + "i1e" + strings.Repeat("e", n)
}

func TestDecodeMaxDepth(t *testing.T) {
	depth := func(n int) func(*Decoder) { return func(d *Decoder) { d.Options.MaxDepth = n } }

	tests := []struct {
		name    string
		input   string
		mod     func(*Decoder)
		wantErr bool
	}{
		{"liste: al limite", nestedLists(3), depth(3), false},
		{"liste: oltre il limite", nestedLists(4), depth(3), true},
		{"dizionari: al limite", nestedDicts(3), depth(3), false},
		{"dizionari: oltre il limite", nestedDicts(4), depth(3), true},
		{"default: 100 livelli", nestedLists(100), nil, false},
		{"default: 101 livelli", nestedLists(101), nil, true},
		{"nessun limite", nestedLists(1000), depth(-1), false},
		{"fratelli non accumulano profondità", "l" + strings.Repeat("le", 5) + "e", depth(2), false},
		{"dizionari fratelli", "d1:ade1:bdee", depth(2), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeOne(tt.input, tt.mod)
			if tt.wantErr {
				var se *BencodeSyntaxError
				if !errors.As(err, &se) {
					t.Errorf("err = %v, want *BencodeSyntaxError", err)
				}
			} else if err != nil {
				t.Errorf("errore inatteso: %v", err)
			}
		})
	}
}

func TestDecodeDeepInputDoesNotOverflowStack(t *testing.T) {
	// Un input malevolo con milioni di 'l' deve fermarsi al limite di profondità.
	_, err := decodeOne(strings.Repeat("l", 5_000_000), nil)
	var se *BencodeSyntaxError
	if !errors.As(err, &se) {
		t.Errorf("err = %v, want *BencodeSyntaxError", err)
	}
}

func TestSyntaxErrorMessage(t *testing.T) {
	err := &BencodeSyntaxError{Pos: 7, Msg: "boom"}
	if got, want := err.Error(), "Bencode error: boom at position 7"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestValidInt(t *testing.T) {
	valid := []string{"0", "1", "-1", "10", "-10", "123456789"}
	invalid := []string{"", "-", "-0", "00", "01", "-01", "-00003", "+1", "1.5", "a", " 1", "--1"}

	for _, s := range valid {
		if !validInt(s) {
			t.Errorf("validInt(%q) = false, want true", s)
		}
	}
	for _, s := range invalid {
		if validInt(s) {
			t.Errorf("validInt(%q) = true, want false", s)
		}
	}
}

func TestValidLen(t *testing.T) {
	valid := []string{"0", "1", "10", "123"}
	invalid := []string{"", "00", "01", "-1", "+1", "1a", " 1"}

	for _, s := range valid {
		if !validLen(s) {
			t.Errorf("validLen(%q) = false, want true", s)
		}
	}
	for _, s := range invalid {
		if validLen(s) {
			t.Errorf("validLen(%q) = true, want false", s)
		}
	}
}

func TestUnmarshal(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []BencodeValue
	}{
		{"intero", "i42e", []BencodeValue{BencodeInt(42)}},
		{"stringa", "4:spam", []BencodeValue{BencodeString("spam")}},
		{"lista vuota", "le", []BencodeValue{BencodeList[BencodeValue]{}}},
		{"dizionario vuoto", "de", []BencodeValue{BencodeDictionary[BencodeValue]{}}},
		{"sequenza", "i1e3:foolede", []BencodeValue{
			BencodeInt(1), BencodeString("foo"), BencodeList[BencodeValue]{}, BencodeDictionary[BencodeValue]{},
		}},
		{"annidato", "d4:listli1ei2ee3:numi3e4:subdd1:ai1eee", []BencodeValue{BencodeDictionary[BencodeValue]{
			"list": BencodeList[BencodeValue]{BencodeInt(1), BencodeInt(2)},
			"num":  BencodeInt(3),
			"subd": BencodeDictionary[BencodeValue]{"a": BencodeInt(1)},
		}}},
		{"stringa binaria", "3:\x00\xff\x01", []BencodeValue{BencodeString("\x00\xff\x01")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Unmarshal([]byte(tt.input))
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got (%#v, %v), want (%#v, nil)", got, err, tt.want)
			}
		})
	}
}

func TestUnmarshalEmpty(t *testing.T) {
	for name, in := range map[string][]byte{"nil": nil, "vuoto": {}} {
		got, err := Unmarshal(in)
		if err != nil || len(got) != 0 {
			t.Errorf("%s: got (%#v, %v), want (vuoto, nil)", name, got, err)
		}
	}
}

func TestUnmarshalTruncated(t *testing.T) {
	for _, in := range []string{"i", "i42", "4:spa", "l", "li1e", "d1:a", "i1e4:sp", "999999999999:abc"} {
		t.Run(in, func(t *testing.T) {
			got, err := Unmarshal([]byte(in))
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
			}
			if got != nil {
				t.Errorf("risultato = %#v, want nil", got)
			}
		})
	}
}

func TestUnmarshalEqualsDecoderLoop(t *testing.T) {
	const input = "d1:ali1ei-2eee3:foo5:helloi7ele"
	got, err := Unmarshal([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	d := NewDecoder(strings.NewReader(input))
	var want []BencodeValue
	for {
		v, err := d.Decode()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, v)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Unmarshal = %#v, Decoder = %#v", got, want)
	}
}

func TestUnmarshalDoesNotShareMemoryWithInput(t *testing.T) {
	data := []byte("l3:abc3:xyze")
	want := BencodeList[BencodeValue]{BencodeString("abc"), BencodeString("xyz")}

	got, err := Unmarshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for i := range data { // sovrascrive l'input dopo la decodifica
		data[i] = 'Z'
	}
	if !reflect.DeepEqual(got, []BencodeValue{want}) {
		t.Errorf("il risultato dipende dall'input: %#v", got)
	}
}

func TestUnmarshalDoesNotModifyInput(t *testing.T) {
	data := []byte("d3:cow3:moo4:spam4:eggse")
	orig := bytes.Clone(data)
	if _, err := Unmarshal(data); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, orig) {
		t.Errorf("input modificato: %q", data)
	}
}

// Proprietà: se Unmarshal riesce, Marshal ricostruisce byte per byte l'input
// (la codifica è canonica); se fallisce, non ritorna risultati parziali.
func FuzzUnmarshal(f *testing.F) {
	for _, s := range []string{"", "i42e", "4:spam", "le", "de", "d3:cow3:moo4:spam4:eggse", "i1e3:foolede", "li1e", "i-0e"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		values, err := Unmarshal(data)
		if err != nil {
			if values != nil {
				t.Fatalf("risultato non nil con errore: %#v, %v", values, err)
			}
			return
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

func FuzzDecode(f *testing.F) {
	for _, s := range []string{"i42e", "4:spam", "le", "de", "d3:cow3:moo4:spam4:eggse", "li1e", "i-0e"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := NewDecoder(strings.NewReader(string(data)))
		for i := 0; i < 1000; i++ {
			v, err := d.Decode()
			if err != nil {
				if v != nil {
					t.Fatalf("valore non nil con errore: %#v, %v", v, err)
				}
				return
			}
			if v == nil {
				t.Fatal("valore nil senza errore")
			}
		}
	})
}

// Test specifici per UnmarshalTo
type testFile struct {
	Length BencodeInt `bencode:"length"`
	Path   []string   `bencode:"path"`
}
type testDoc struct {
	Name    string                    `bencode:"name"`
	Size    int                       `bencode:"size"`
	Private bool                      `bencode:"private"`
	Raw     BencodeString             `bencode:"raw"`
	Files   []testFile                `bencode:"files"`
	Meta    map[string]int64          `bencode:"meta"`
	Tags    BencodeList[BencodeValue] `bencode:"tags"`
	Missing *int                      `bencode:"missing"` // assente nel dato: deve restare nil
	NoTag   string                    // senza tag: ignorato
}

var testDocData = strings.Join([]string{
	"d",
	"5:extra", "i1e", // chiave sconosciuta: ignorata
	"5:files", "l",
	"d", "6:length", "i10e", "4:path", "l", "1:a", "1:b", "e", "e",
	"d", "6:length", "i20e", "4:path", "l", "1:c", "e", "e",
	"e",
	"4:meta", "d", "1:x", "i1e", "1:y", "i2e", "e",
	"4:name", "5:hello",
	"7:private", "i1e",
	"3:raw", "3:abc",
	"4:size", "i42e",
	"4:tags", "l", "3:foo", "i7e", "e",
	"e",
}, "")

func TestUnmarshalTo(t *testing.T) {
	var got testDoc
	if err := UnmarshalTo([]byte(testDocData), &got); err != nil {
		t.Fatalf("UnmarshalTo error: %v", err)
	}

	want := testDoc{
		Name:    "hello",
		Size:    42,
		Private: true,
		Raw:     "abc",
		Files: []testFile{
			{Length: 10, Path: []string{"a", "b"}},
			{Length: 20, Path: []string{"c"}},
		},
		Meta: map[string]int64{"x": 1, "y": 2},
		Tags: BencodeList[BencodeValue]{BencodeString("foo"), BencodeInt(7)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got: %+v\nwant: %+v", got, want)
	}
}

func TestUnmarshalToErrors(t *testing.T) {
	var i8 int8
	var i64 int64
	var s struct {
		Name string `bencode:"name"`
	}

	tests := []struct {
		name string
		data string
		dst  any
	}{
		{"dst non puntatore", "i1e", testDoc{}},
		{"dst nil", "i1e", (*testDoc)(nil)},
		{"input vuoto", "", &i64},
		{"tipo non compatibile", "d4:namei1ee", &s},
		{"overflow int8", "i300e", &i8},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := UnmarshalTo([]byte(tc.data), tc.dst); err == nil {
				t.Errorf("expected %v, received nil", tc.name)
			}
		})
	}
}
