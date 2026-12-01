package bencode

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

// tipo di supporto per leggere uno stream di dati byte per byte
type reader struct {
	br  *bufio.Reader
	pos int64
}

func newReader(r io.Reader) *reader {
	return &reader{br: bufio.NewReader(r), pos: 0}
}

// controlla che lo stream abbia ancora byte da leggere
func (r *reader) hasMore() (bool, error) {
	_, err := r.br.Peek(1)
	switch err {
	case nil: //lo stream ha ancora byte non letti
		return true, nil
	case io.EOF: //lo stream è terminato senza errori, finito di leggere
		return false, nil
	default: //qualsiasi altro caso va gestito come errore nello stream
		return false, err
	}
}

// leggi il prossimo byte senza consumarlo
func (r *reader) peek() (byte, error) {
	b, err := r.br.Peek(1)
	if err != nil {
		return 0, readError(err)
	}
	return b[0], nil
}

// salta il prossimo byte
func (r *reader) consume() {
	r.br.Discard(1)
	r.pos++
}

// leggi al più max byte dallo stream, finché non viene incontrato un byte con valore until
func (r *reader) readUntil(until byte, max int) ([]byte, error) {
	buf, err := r.br.Peek(max + 1)
	i := bytes.IndexByte(buf, until)
	if i < 0 { //until non è stato trovato
		if err == nil || errors.Is(err, bufio.ErrBufferFull) {
			return nil, io.ErrShortBuffer
		}
		return nil, readError(err)
	}
	r.br.Discard(i + 1)
	r.pos += int64(i) + 1
	return buf[:i], nil
}

// leggi n byte dallo stream, e ritorna un buffer contenente i valori letti
func (r *reader) read(n int64) ([]byte, error) {
	var buf bytes.Buffer
	read, err := io.CopyN(&buf, r.br, n)
	if err != nil {
		return nil, readError(err)
	}
	r.pos += read
	return buf.Bytes(), nil
}

// wrapper per evitare che un errore io.EOF venga considerato corretto da hasMore()
func readError(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
