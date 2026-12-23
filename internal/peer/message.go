package peer

import (
	"encoding/binary"
	"fmt"
)

type MessageID uint8

const (
	MsgChoke MessageID = iota
	MsgUnchoke
	MsgInterested
	MsgNotInterested
	MsgHave
	MsgBitfield
	MsgRequest
	MsgPiece
	MsgCancel

	havePayloadLen = 4
)

func (id MessageID) String() string {
	switch id {
	case MsgChoke:
		return "choke"
	case MsgUnchoke:
		return "unchoke"
	case MsgInterested:
		return "interested"
	case MsgNotInterested:
		return "not interested"
	case MsgHave:
		return "have"
	case MsgBitfield:
		return "bitfield"
	case MsgRequest:
		return "request"
	case MsgPiece:
		return "piece"
	case MsgCancel:
		return "cancel"
	default:
		return ""
	}
}

func (id MessageID) PayloadLenght() int {
	switch id {
	case MsgChoke, MsgUnchoke, MsgInterested, MsgNotInterested:
		return 0
	case MsgHave:
		return havePayloadLen
	case MsgRequest, MsgCancel:
		return blockRequestPayloadLen
	default:
		return -1
	}
}

const (
	LenghtPrefixSize = 4
	MaxMessageLenght = 1 << 20
)

type Message struct {
	KeepAlive bool
	ID        MessageID
	Payload   []byte
}

func NewMessage(id MessageID, payload []byte) *Message {
	return &Message{ID: id, Payload: payload}
}

func NewKeepAlive() *Message {
	return &Message{KeepAlive: true}
}

func NewHaveMessage(index uint32) *Message {
	payload := make([]byte, havePayloadLen)
	binary.BigEndian.PutUint32(payload, index)
	return NewMessage(MsgHave, payload)
}

func NewBitfieldMessage(b *Bitfield) *Message {
	return NewMessage(MsgBitfield, b.Bits)
}

func NewRequestMessage(r *BlockRequest) *Message {
	return NewMessage(MsgRequest, r.Marshal())
}
func NewCancelMessage(r *BlockRequest) *Message {
	return NewMessage(MsgCancel, r.Marshal())
}

func NewPieceMessage(b *Block) *Message {
	return NewMessage(MsgPiece, b.Marshal())
}

func NewChokeMessage() *Message {
	return NewMessage(MsgChoke, nil)
}
func NewUnchokeMessage() *Message {
	return NewMessage(MsgUnchoke, nil)
}
func NewInterestedMessage() *Message {
	return NewMessage(MsgInterested, nil)
}
func NewNotInterestedMessage() *Message {
	return NewMessage(MsgNotInterested, nil)
}

func (m *Message) Validate() error {
	if m.KeepAlive {
		if m.ID != 0 || len(m.Payload) != 0 {
			return &MessageError{Msg: "keep-alive message with payload or ID found"}
		}
		return nil
	}
	return m.ValidateHeader()
}

func (m *Message) ValidateHeader() error {
	payloadLen := len(m.Payload)
	if 1+payloadLen > MaxMessageLenght {
		return &MessageError{Msg: fmt.Sprintf("message too long, have %d byte, maximum %d byte", payloadLen, MaxMessageLenght)}
	}
	want := m.ID.PayloadLenght()
	if want != -1 && payloadLen != want {
		return &MessageError{Msg: fmt.Sprintf("message has wrong payload size, got %d byte, expected %d byte", payloadLen, want)}
	}
	if m.ID == MsgPiece && payloadLen < blockHeaderLen {
		return &MessageError{Msg: fmt.Sprintf("piece messagee has wrong payload size, got %d byte, expected at least %d byte", payloadLen, blockHeaderLen)}
	}
	return nil
}

func (m *Message) Marshal() ([]byte, error) {
	err := m.Validate()
	if err != nil {
		return nil, err
	}
	if m.KeepAlive {
		return make([]byte, LenghtPrefixSize), nil
	}
	payloadLen := len(m.Payload)
	buf := make([]byte, LenghtPrefixSize+1+payloadLen)
	binary.BigEndian.PutUint32(buf, uint32(1+payloadLen))
	buf[LenghtPrefixSize] = byte(m.ID)
	copy(buf[LenghtPrefixSize+1:], m.Payload)
	return buf, nil
}

func ParseMessage(body []byte) (*Message, error) {
	if len(body) == 0 {
		return NewKeepAlive(), nil
	}
	m := NewMessage(MessageID(body[0]), body[1:])
	err := m.Validate()
	if err != nil {
		return nil, err
	}
	return m, nil
}

//utility function per trasformare message -> block/bitfield

func (m *Message) ToHave() uint32 {
	return binary.BigEndian.Uint32(m.Payload)
}

func (m *Message) ToBitfield() *Bitfield {
	return CreateBitfield(m.Payload)
}

func (m *Message) ToRequest() (*BlockRequest, error) {
	return ParseBlockRequest(m.Payload)
}

func (m *Message) ToBlock() (*Block, error) {
	return ParseBlock(m.Payload)
}
