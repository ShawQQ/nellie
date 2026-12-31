package session

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/ShawQQ/nellie/internal/peer"
)

//funzioni di utilità per la lettura/scrittura di peer.Message da una connessione

func ReadMessage(r io.Reader) (*peer.Message, error) {
	var prefix [peer.LengthPrefixSize]byte
	_, err := io.ReadFull(r, prefix[:])
	if err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(prefix[:])
	if length > peer.MaxMessageLength {
		return nil, &peer.MessageError{Msg: fmt.Sprintf("message too long, have %d byte, maximum %d byte", length, peer.MaxMessageLength)}
	}
	body := make([]byte, length)
	_, err = io.ReadFull(r, body)
	if err != nil {
		return nil, err
	}
	return peer.ParseMessage(body)
}

func WriteMessage(w io.Writer, m *peer.Message) error {
	buf, err := m.Marshal()
	if err != nil {
		return err
	}
	_, err = w.Write(buf)
	return err
}
