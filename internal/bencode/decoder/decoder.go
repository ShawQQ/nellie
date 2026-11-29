package bencode

import (
	"bufio"
	"fmt"
	"io"
)

type Decoder struct {
	Options *DecoderOptions
	r       *bufio.Reader
	pos     int64
	depth   int
	err     error
}

func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{
		r: bufio.NewReader(r),
		Options: &DecoderOptions{
			MaxDepth: maximumRecursionDepth,
			Strict:   true,
		},
		pos:   0,
		depth: 0,
		err:   nil,
	}
}

func (d *Decoder) Decode(v any) {

}

func Decode(data []byte, options DecodeOptions) ([]BencodeValue, error) {
	d := decoder{data: data, options: options}
	var values []BencodeValue
	for d.pos < len(d.data) {
		v, err = d.decodeValue()
		if err != nil {
			return nil, err
		}

		values = append(values, v)
	}
	return values, nil
}

func (d *Decoder) errorf(format string, args ...any) error {
	return &SyntaxError{Pos: d.pos, Msg: fmt.Sprintf(format, args)}
}

func (d *Decoder) decodeValue() (BencodeValue, error) {
	switch c := d.data[d.pos]; {
	case c == 'i':
		return d.decodeInt()
	case c == 'l':
		return d.decodeList()
	case c == 'd':
		return d.decodeDictionary()
	case '0' <= c && c <= '9':
		return d.decodeString()
	default:
		return nil, d.errorf("Invalid value type %q", c)
	}
}

func (d *Decoder) decodeInt() (int64, error) {
	return 0, nil
}
func (d *Decoder) decodeString() (string, error) {
	return "", nil
}
func (d *Decoder) decodeList() ([]BencodeValue, error) {
	return nil, nil
}
func (d *Decoder) decodeDictionary() (map[string]BencodeValue, error) {
	return nil, nil
}
