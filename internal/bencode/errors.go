package bencode

import "fmt"

type BencodeSyntaxError struct {
	Pos int
	Msg string
}

func (e *BencodeSyntaxError) Error() string {
	return fmt.Sprintf("Bencode error: %s at position %d", e.Msg, e.Pos)
}
