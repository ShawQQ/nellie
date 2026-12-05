package bencode

import (
	"fmt"
	"io"
	"slices"
)

type Encoder struct {
	Options EncoderOptions
	dst     io.Writer
	w       *writer
	depth   int
	err     error
}

func NewEncoder(w io.Writer) *Encoder {
	return &Encoder{
		dst: w,
		w:   newWriter(),
	}
}

// Trasforma uno stream di []BencodeValue nella loro rappresentazione in []byte, se possibile. In caso di errore
// la conversione viene troncata, e viene ritornato unicamente il codice di errore.
func Marshal(data []BencodeValue) ([]byte, error) {
	e := &Encoder{w: newWriter()}
	err := e.build(data)
	if err != nil {
		return nil, err
	}
	return e.w.bytes(), nil
}

// codifica lo stream di BencodeValue passato, con le opzioni specificate da Options. Il risultato della
// codifica si troverà sul writer passato al momento della creazione del Encoder
func (e *Encoder) Encode(data []BencodeValue) error {
	if e.err != nil {
		return e.err
	}
	e.err = e.build(data)
	if e.err != nil {
		return e.err
	}
	if e.w.pos() == 0 { //scritti 0 byte, non ha senso scrivere su dst
		return nil
	}
	_, e.err = e.dst.Write(e.w.bytes())
	return e.err
}

func (e *Encoder) build(data []BencodeValue) error {
	e.w.begin()
	e.depth = 0
	for _, v := range data {
		err := e.encodeValue(v)
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *Encoder) encodeValue(v BencodeValue) error {
	switch t := v.(type) {
	case BencodeInt:
		e.encodeInt(t)
	case BencodeString:
		e.encodeString(t)
	case BencodeList[BencodeValue]:
		return e.encodeList(t)
	case BencodeDictionary[BencodeValue]:
		return e.encodeDictionary(t)
	default:
		return &BencodeEncodeError{Msg: fmt.Sprintf("Invalid type %T", t), Pos: int(e.w.pos())}
	}
	return nil
}

func (e *Encoder) encodeInt(v BencodeInt) {
	e.w.writeByte('i')
	e.w.writeInt(int64(v))
	e.w.writeByte('e')
}

func (e *Encoder) encodeString(v BencodeString) {
	e.w.writeInt(int64(len(v)))
	e.w.writeByte(':')
	e.w.writeString(string(v))
}

func (e *Encoder) encodeList(list BencodeList[BencodeValue]) error {
	err := e.enter()
	if err != nil {
		return err
	}
	e.w.writeByte('l')
	for _, v := range list {
		err := e.encodeValue(v)
		if err != nil {
			return err
		}
	}
	e.leave()
	e.w.writeByte('e')
	return nil
}

func (e *Encoder) encodeDictionary(dict BencodeDictionary[BencodeValue]) error {
	err := e.enter()
	if err != nil {
		return err
	}
	e.w.writeByte('d')
	keys := e.sortDictionaryKeys(dict)
	for _, k := range keys {
		e.encodeString(BencodeString(k))
		err := e.encodeValue(dict[k])
		if err != nil {
			return err
		}
	}
	e.leave()
	e.w.writeByte('e')
	return nil
}

// standard bencode richiede le chiavi in ordine lessicografico
func (e *Encoder) sortDictionaryKeys(dict BencodeDictionary[BencodeValue]) []string {
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// funzione di utilità per controllare la ricorsione di liste/dizionari
func (e *Encoder) enter() error {
	max := e.Options.maxDepth()
	if max > 0 && e.depth >= max {
		return &BencodeEncodeError{Msg: fmt.Sprintf("Maximum recursion level %d reached", max), Pos: int(e.w.pos())}
	}
	e.depth++
	return nil
}

func (e *Encoder) leave() {
	e.depth--
}
