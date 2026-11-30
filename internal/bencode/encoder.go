package bencode

type Encoder struct {
	Options EncoderOptions
	w       *writer
	err     error
}

func (e *Encoder) Encode(v BencodeValue) ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	buf, err := e.encodeValue(v)
	if err != nil {
		return nil, err
	}
	return buf, nil
}

func (e *Encoder) encodeValue(v BencodeValue) ([]byte, error) {
	switch t := v.(type) {
	case BencodeInt:
		return e.encodeInt(t)
	case BencodeString:
		return e.encodeString(t)
	case BencodeList:
		return e.encodeList(t)
	case BencodeDictionary:
		return e.encodeDictionary(t)
	default:
		return nil, nil
	}
}

func (e *Encoder) encodeInt(v BencodeInt) ([]byte, error) {
	return nil, nil
}

func (e *Encoder) encodeString(v BencodeString) ([]byte, error) {
	return nil, nil
}

func (e *Encoder) encodeList(v BencodeList) ([]byte, error) {
	return nil, nil
}

func (e *Encoder) encodeDictionary(v BencodeDictionary) ([]byte, error) {
	return nil, nil
}
