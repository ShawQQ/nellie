package piece

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"sync"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/peer"
)

// io.WriterAt in memoria con errore iniettabile
type memoryWriter struct {
	mu   sync.Mutex
	data []byte
	err  error
}

func (m *memoryWriter) WriteAt(b []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return 0, m.err
	}
	return copy(m.data[off:], b), nil
}

// due pezzi interi e uno più corto, con contenuto riconoscibile
func newStorage(t *testing.T) (*PieceStorage, []byte, *memoryWriter) {
	t.Helper()
	content := make([]byte, 2*testPieceLen+100)
	for i := range content {
		content[i] = byte(i % 251)
	}
	var hashes []byte
	for i := 0; i < len(content); i += testPieceLen {
		sum := sha1.Sum(content[i:min(i+testPieceLen, len(content))])
		hashes = append(hashes, sum[:]...)
	}
	m := testMetadata(uint64(len(content)))
	m.Info.Pieces = bencode.BencodeString(hashes)
	out := &memoryWriter{data: make([]byte, len(content))}
	s, err := NewPieceStorage(m, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return s, content, out
}

// salva il pezzo index a blocchi, dall'ultimo al primo
func storePiece(t *testing.T, s *PieceStorage, content []byte, index int) {
	t.Helper()
	data := content[index*testPieceLen : min((index+1)*testPieceLen, len(content))]
	for begin := (len(data) - 1) / peer.BlockSize * peer.BlockSize; begin >= 0; begin -= peer.BlockSize {
		block := &peer.Block{Index: uint32(index), Begin: uint32(begin), Data: data[begin:min(begin+peer.BlockSize, len(data))]}
		if err := s.Store(block); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

func TestNewPieceStorageInvalid(t *testing.T) {
	var se *PieceStorageError
	if _, err := NewPieceStorage(nil, nil); !errors.As(err, &se) {
		t.Fatalf("nil metadata: got %v", err)
	}
	m := testMetadata(1)
	m.Info.PieceLength = 0
	if _, err := NewPieceStorage(m, nil); !errors.As(err, &se) {
		t.Fatalf("zero piece length: got %v", err)
	}
}

func TestStorageWritesVerifiedPieces(t *testing.T) {
	s, content, out := newStorage(t)
	for _, index := range []int{2, 0, 1} {
		storePiece(t, s, content, index)
		data, err := s.Verify(uint32(index))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := content[index*testPieceLen : min((index+1)*testPieceLen, len(content))]; !bytes.Equal(data, want) {
			t.Fatalf("piece %d: got %d byte, want %d", index, len(data), len(want))
		}
	}
	if !bytes.Equal(out.data, content) {
		t.Fatal("written content differs")
	}
	if len(s.pending) != 0 {
		t.Fatalf("%d buffers not released", len(s.pending))
	}
}

func TestStorageCopiesBlockData(t *testing.T) {
	s, content, _ := newStorage(t)
	data := bytes.Clone(content[2*testPieceLen:])
	if err := s.Store(&peer.Block{Index: 2, Data: data}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	clear(data) //il buffer di lettura può essere riusato
	if _, err := s.Verify(2); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStorageRejectsBlocks(t *testing.T) {
	s, _, _ := newStorage(t)
	tests := map[string]*peer.Block{
		"index out of range": {Index: 3, Data: []byte{1}},
		"huge index":         {Index: 1<<32 - 1, Data: []byte{1}},
		"overflows piece":    {Index: 0, Begin: testPieceLen - 1, Data: []byte{1, 2}},
		"overflows last":     {Index: 2, Data: make([]byte, 101)},
	}
	for name, block := range tests {
		t.Run(name, func(t *testing.T) {
			var se *PieceStorageError
			if err := s.Store(block); !errors.As(err, &se) {
				t.Fatalf("expected *PieceStorageError, got %v", err)
			}
		})
	}
}

func TestStorageVerifyFailures(t *testing.T) {
	s, content, out := newStorage(t)
	var se *PieceStorageError
	if _, err := s.Verify(0); !errors.As(err, &se) {
		t.Fatalf("no data: got %v", err)
	}

	if err := s.Store(&peer.Block{Index: 0, Data: []byte("corrupted")}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := s.Verify(0); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("got %v, want ErrHashMismatch", err)
	}
	if len(s.pending) != 0 || !bytes.Equal(out.data, make([]byte, len(content))) {
		t.Fatal("corrupted piece kept or written")
	}

	out.err = errors.New("disk full")
	storePiece(t, s, content, 0)
	if _, err := s.Verify(0); !errors.As(err, &se) || errors.Is(err, ErrHashMismatch) {
		t.Fatalf("write failure: got %v", err)
	}
}

func TestStorageWithoutWriter(t *testing.T) {
	s, content, _ := newStorage(t)
	s.out = nil
	storePiece(t, s, content, 0)
	if _, err := s.Verify(0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStorageConcurrent(t *testing.T) {
	s, content, out := newStorage(t)
	var wg sync.WaitGroup
	for index := range 3 {
		wg.Go(func() {
			storePiece(t, s, content, index)
			if _, err := s.Verify(uint32(index)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if !bytes.Equal(out.data, content) {
		t.Fatal("written content differs")
	}
}
