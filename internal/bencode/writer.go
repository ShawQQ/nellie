package bencode

import (
	"bufio"
	"io"
)

type writer struct {
	bw  *bufio.Writer
	pos int64
}

func newWriter(w io.Writer) *writer {
	return &writer{bw: bufio.NewWriter(w), pos: 0}
}
