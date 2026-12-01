package bencode

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type Decoder struct {
	Options DecoderOptions
	r       *reader
	depth   int
	err     error
}

func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{
		r: newReader(r),
	}
}

// Trasforma uno stream di []byte nella loro rappresentazione bencode, se possibile. In caso di errore
// la conversione viene troncata, e viene ritornato unicamente il codice di errore.
func Unmarshal(data []byte) ([]BencodeValue, error) {
	d := NewDecoder(bytes.NewReader(data))
	var values []BencodeValue
	for {
		v, err := d.Decode()
		if err == io.EOF { // fine pulita: tutti i dati sono stati consumati
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
}

// decodifica lo stream di byte passato al Decoder attuale, con le opzioni specificate da Options.
func (d *Decoder) Decode() (BencodeValue, error) {
	if d.err != nil { //evita chiamate su un decoder andato in errore
		return nil, d.err
	}
	ok, err := d.r.hasMore()
	if err != nil {
		d.err = err
		return nil, err
	}
	if !ok {
		return nil, io.EOF
	}
	v, err := d.value()
	if err != nil {
		d.err = err
		return nil, err
	}
	return v, nil
}

// funziona di utilità per convertire tipo Go -> BencodeValue ed evitare valori non-nil in caso di errore
func widen(v BencodeValue, err error) (BencodeValue, error) {
	if err != nil {
		return nil, err
	}
	return v, nil
}

// funziona di utilità per leggere interi contenuti negli stream bencode
func (d *Decoder) readNumber(delim byte, start int64) (string, error) {
	s, err := d.r.readUntil(delim, int(d.Options.maxNumLen()))
	if errors.Is(err, io.ErrShortBuffer) {
		return "", &BencodeSyntaxError{Msg: "Number too long", Pos: int(start)}
	}
	return string(s), err
}

func (d *Decoder) value() (BencodeValue, error) {
	c, err := d.r.peek()
	if err != nil {
		return nil, err
	}
	switch {
	case '0' <= c && c <= '9':
		return widen(d.decodeString())
	case c == 'i':
		return widen(d.decodeInt())
	case c == 'l':
		return widen(d.decodeList())
	case c == 'd':
		return widen(d.decodeDictionary())
	default:
		return nil, &BencodeSyntaxError{Msg: fmt.Sprintf("Invalid value type %q", c), Pos: int(d.r.pos)}
	}
}

func (d *Decoder) decodeString() (BencodeString, error) {
	start := d.r.pos
	strLen, err := d.readNumber(':', start)
	if err != nil {
		return "", err
	}
	if !validLen(strLen) {
		return "", &BencodeSyntaxError{Msg: fmt.Sprintf("Invalid string length %q", strLen), Pos: int(start)}
	}
	n, err := strconv.ParseInt(strLen, 10, 64)
	if err != nil {
		return "", &BencodeSyntaxError{Msg: fmt.Sprintf("Invalid string length %q", strLen), Pos: int(start)}
	}
	b, err := d.r.read(n)
	if err != nil {
		return "", err
	}
	return BencodeString(b), nil
}

func validLen(s string) bool {
	strLen := len(s)
	if s == "" {
		return false
	}
	if strLen > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < strLen; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (d *Decoder) decodeInt() (BencodeInt, error) {
	start := d.r.pos
	d.r.consume() //rimuovi 'i'
	s, err := d.readNumber('e', start)
	if err != nil {
		return 0, err
	}
	if !d.Options.LenientInts && !validInt(s) {
		return 0, &BencodeSyntaxError{Msg: fmt.Sprintf("%q is not a valid integer", s), Pos: int(start)}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, &BencodeSyntaxError{Msg: fmt.Sprintf("%q is not a valid integer", s), Pos: int(start)}
	}
	return BencodeInt(n), nil
}

// https://www.bittorrent.org/beps/bep_0003.html per standard formato interi bencode
func validInt(s string) bool {
	digits := strings.TrimPrefix(s, "-")
	switch {
	case digits == "":
		return false
	case digits == "0":
		return s == "0"
	}
	if digits[0] < '1' || digits[0] > '9' { //0 come primo elemento non valido
		return false
	}
	for i := 1; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	return true
}

func (d *Decoder) decodeList() (BencodeList, error) {
	err := d.enter()
	if err != nil {
		return nil, err
	}
	d.r.consume() // rimuovi 'l'
	list := BencodeList{}
	var lastErr error
	lastErr = nil
	for {
		c, err := d.r.peek()
		if err != nil {
			lastErr = err
			break
		}
		if c == 'e' {
			d.r.consume() //rimuovi 'e'
			break
		}
		v, err := d.value()
		if err != nil {
			lastErr = err
			break
		}
		list = append(list, v)
	}
	d.leave()
	if lastErr != nil {
		list = nil
	}
	return list, lastErr
}

func (d *Decoder) decodeDictionary() (BencodeDictionary, error) {
	err := d.enter()
	if err != nil {
		return nil, err
	}
	d.r.consume() //rimuovi 'd'
	dict := make(BencodeDictionary)
	var prevKey BencodeString //ultima chiave trovata
	var lastErr error
	lastErr = nil
	for {
		c, err := d.r.peek()
		if err != nil {
			lastErr = err
			break
		}
		if c == 'e' {
			d.r.consume() //rimuovi 'e'
			break
		}
		keyOffset := d.r.pos
		key, err := d.decodeString()
		if err != nil {
			lastErr = err
			break
		}
		if len(dict) > 0 && key <= prevKey {
			lastErr = &BencodeSyntaxError{Msg: fmt.Sprintf("Key out of order: %q", key), Pos: int(keyOffset)}
			break
		}
		prevKey = key
		v, err := d.value()
		if err != nil {
			lastErr = err
			break
		}
		dict[string(key)] = v
	}
	d.leave()
	if lastErr != nil {
		dict = nil //se presente un errore butta tutto
	}
	return dict, lastErr
}

// funzione di utilità per controllare la ricorsione di liste/dizionari
func (d *Decoder) enter() error {
	max := d.Options.maxDepth()
	if max > 0 && d.depth >= max {
		return &BencodeSyntaxError{Msg: fmt.Sprintf("Maximum recursion level %d reached", max), Pos: int(d.r.pos)}
	}
	d.depth++
	return nil
}

func (d *Decoder) leave() {
	d.depth--
}
