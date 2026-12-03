package bencode

import "fmt"

type BencodeSyntaxError struct {
	Pos int
	Msg string
}

func (e *BencodeSyntaxError) Error() string {
	return fmt.Sprintf("Bencode error: %s at position %d", e.Msg, e.Pos)
}

type BencodeEncodeError struct {
	Pos int
	Msg string
}

func (e *BencodeEncodeError) Error() string {
	return fmt.Sprintf("Bencode encode error: %s at position %d", e.Msg, e.Pos)
}

type BencodeUnmarshalError struct {
	Msg string
}

func (e *BencodeUnmarshalError) Error() string {
	return fmt.Sprintf("Bencode error: %s", e.Msg)
}
