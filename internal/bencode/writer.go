package bencode

import (
	"bytes"
	"strconv"
)

// tipo di supporto per scrivere uno stream di dati byte per byte
type writer struct {
	buf     bytes.Buffer
	scratch [24]byte
}

func newWriter() *writer {
	return &writer{}
}

func (w *writer) begin() {
	w.buf.Reset()
}
func (w *writer) pos() int64 {
	return int64((w.buf.Len()))
}

func (w *writer) writeByte(b byte) {
	w.buf.WriteByte(b)
}

func (w *writer) writeString(s string) {
	w.buf.WriteString(s)
}

func (w *writer) writeInt(n int64) {
	b := strconv.AppendInt(w.scratch[:0], n, 10)
	w.buf.Write(b)
}

func (w *writer) bytes() []byte {
	return w.buf.Bytes()
}
