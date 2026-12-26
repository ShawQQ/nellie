package peer

import (
	"encoding/binary"
	"fmt"
)

const (
	blockRequestPayloadLen = 12
	blockHeaderLen         = 8
	BlockSize              = 16 * 1024 //BEP 3 16Kb per blocco
)

type BlockRequest struct {
	Index  uint32
	Begin  uint32
	Lenght uint32
}

func (r *BlockRequest) Marshal() []byte {
	res := make([]byte, blockRequestPayloadLen)
	binary.BigEndian.PutUint32(res[0:4], r.Index)
	binary.BigEndian.PutUint32(res[4:8], r.Begin)
	binary.BigEndian.PutUint32(res[8:12], r.Lenght)
	return res
}

func ParseBlockRequest(payload []byte) (*BlockRequest, error) {
	if len(payload) != blockRequestPayloadLen {
		return nil, &MessageError{Msg: fmt.Sprintf("block has wrog size, found %d, expected %d", len(payload), blockRequestPayloadLen)}
	}
	return &BlockRequest{
		Index:  binary.BigEndian.Uint32(payload[0:4]),
		Begin:  binary.BigEndian.Uint32(payload[4:8]),
		Lenght: binary.BigEndian.Uint32(payload[8:12]),
	}, nil
}

type Block struct {
	Index uint32
	Begin uint32
	Data  []byte
}

func (b *Block) Marshal() []byte {
	res := make([]byte, blockHeaderLen+len(b.Data))
	binary.BigEndian.PutUint32(res[0:4], b.Index)
	binary.BigEndian.PutUint32(res[4:8], b.Begin)
	copy(res[blockHeaderLen:], b.Data)
	return res
}

func ParseBlock(payload []byte) (*Block, error) {
	if len(payload) < blockHeaderLen {
		return nil, &MessageError{Msg: fmt.Sprintf("block has wrog size, found %d, expected %d", len(payload), blockRequestPayloadLen)}
	}
	return &Block{
		Index: binary.BigEndian.Uint32(payload[0:4]),
		Begin: binary.BigEndian.Uint32(payload[4:8]),
		Data:  payload[blockHeaderLen:],
	}, nil
}
