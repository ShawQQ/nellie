package piece

import (
	"crypto/sha1"
	"fmt"
	"io"
	"sync"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

type StoreFunc func(b *peer.Block) error

type PieceStorage struct {
	mu          sync.Mutex
	hashes      string
	pieceLenght uint64
	total       uint64
	pending     map[uint32][]byte
	out         io.WriterAt
}

func NewPieceStorage(m *torrent.TorrentMetadata, out io.WriterAt) (*PieceStorage, error) {
	if m == nil || m.Info.PieceLength <= 0 {
		return nil, &PieceStorageError{Msg: "invalid torrent metadata"}
	}
	return &PieceStorage{
		hashes:      string(m.Info.Pieces),
		pieceLenght: uint64(m.Info.PieceLength),
		total:       m.TotalSize,
		pending:     make(map[uint32][]byte),
		out:         out,
	}, nil
}

func (s *PieceStorage) Store(b *peer.Block) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := uint64(b.Index) * s.pieceLenght
	if start >= s.total {
		return &PieceStorageError{Msg: "piece index out of range"}
	}
	size := min(s.pieceLenght, s.total-start)
	if uint64(b.Begin)+uint64(len(b.Data)) > size {
		return &PieceStorageError{Msg: "invalid block size, overflows piece"}
	}
	buf, ok := s.pending[b.Index]
	if !ok {
		buf = make([]byte, size)
		s.pending[b.Index] = buf
	}
	copy(buf[b.Begin:], b.Data)
	return nil
}

func (s *PieceStorage) Verify(index uint32) ([]byte, error) {
	s.mu.Lock()
	buf, ok := s.pending[index]
	delete(s.pending, index)
	s.mu.Unlock()
	if !ok {
		return nil, &PieceStorageError{Msg: fmt.Sprintf("no data for piece index %d", index)}
	}
	offset := int(index) * sha1.Size
	sum := sha1.Sum(buf)
	if offset+sha1.Size > len(s.hashes) || string(sum[:]) != s.hashes[offset:offset+sha1.Size] {
		return nil, ErrHashMismatch
	}
	if s.out != nil {
		_, err := s.out.WriteAt(buf, int64(uint64(index)*s.pieceLenght))
		if err != nil {
			return nil, &PieceStorageError{Msg: fmt.Sprintf("can't write piece %d, got: %s", index, err)}
		}
	}
	return buf, nil
}
