package bencode

import (
	"bufio"
	"io"
)

type reader struct {
	br  *bufio.Reader
	pos int64
}

func newReader(r io.Reader) *reader {
	return &reader{br: bufio.NewReader(r)}
}
