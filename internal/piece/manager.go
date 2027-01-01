package piece

import (
	"errors"
	"io"
	"sync"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

const MaxStrikes = 5 //pezzi invalidi massimi prima del ban

type PieceDownloader interface {
	Join(p *peer.Peer) error
	Leave(id peer.PeerId)
	Have(id peer.PeerId, index uint32) error
	Interesting(id peer.PeerId) bool
	Next(id peer.PeerId, n int) ([]peer.BlockRequest, <-chan struct{}, error)
	Deliver(id peer.PeerId, b *peer.Block) ([]peer.PeerId, error)
	Release(id peer.PeerId)
	Banned(id peer.PeerId) bool
	Done() <-chan struct{}
}
type PieceUploader interface {
	Available() (*peer.Bitfield, int)
	CompletedSince(cursor int) ([]uint32, int)
	Changed() <-chan struct{}
	ReadBlock(r peer.BlockRequest) ([]byte, error)
}

type Store interface {
	io.ReaderAt
	io.WriterAt
}

type Manager struct {
	Queue       *PieceQueue
	Storage     *PieceStorage
	Store       Store
	PieceLength uint64
	Total       uint64

	//strikes ha accesso concorrente
	mu      sync.Mutex
	strikes map[peer.PeerId]int
}

func NewManager(m *torrent.TorrentMetadata, store Store) (*Manager, error) {
	queue, err := NewPieceQueue(m)
	if err != nil {
		return nil, err
	}
	if store == nil {
		return nil, &PieceStorageError{Msg: "store can't be nil"}
	}
	storage, err := NewPieceStorage(m, store)
	if err != nil {
		return nil, err
	}
	return &Manager{
		Queue:       queue,
		Storage:     storage,
		Store:       store,
		PieceLength: uint64(m.Info.PieceLength),
		Total:       m.TotalSize,
		strikes:     make(map[peer.PeerId]int),
	}, nil
}

func (m *Manager) Join(p *peer.Peer) error {
	if p != nil && m.Banned(p.PeerId) {
		return ErrPeerBanned
	}
	return m.Queue.AddPeer(p)
}

func (m *Manager) Leave(id peer.PeerId) {
	m.Queue.RemovePeer(id)
}

func (m *Manager) Have(id peer.PeerId, index uint32) error {
	return m.Queue.Have(id, index)
}

func (m *Manager) Interesting(id peer.PeerId) bool {
	return m.Queue.Interesting(id)
}

func (m *Manager) Next(id peer.PeerId, n int) ([]peer.BlockRequest, <-chan struct{}, error) {
	if m.Banned(id) {
		return nil, nil, ErrPeerBanned
	}
	return m.Queue.Acquire(id, n)
}

func (m *Manager) Release(id peer.PeerId) {
	m.Queue.ReleaseAll(id)
}

func (m *Manager) Deliver(id peer.PeerId, b *peer.Block) ([]peer.PeerId, error) {
	complete, err := m.Queue.Receive(id, b, m.Storage.Store)
	if err != nil || !complete {
		return nil, err
	}
	_, err = m.Storage.Verify(b.Index)
	if errors.Is(err, ErrHashMismatch) {
		return m.reject(b.Index)
	}
	if err != nil {
		return nil, ErrStoreFailed
	}
	return nil, m.Queue.Complete(b.Index)
}

func (m *Manager) Banned(id peer.PeerId) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.strikes[id] >= MaxStrikes
}

func (m *Manager) Done() <-chan struct{} {
	return m.Queue.Done()
}

func (m *Manager) State(index uint32) (PieceState, error) {
	return m.Queue.State(index)
}

func (m *Manager) Available() (*peer.Bitfield, int) {
	return m.Queue.Available()
}
func (m *Manager) CompletedSince(cursor int) ([]uint32, int) {
	return m.Queue.CompletedSince(cursor)
}
func (m *Manager) Changed() <-chan struct{} {
	return m.Queue.Changed()
}

func (m *Manager) ReadBlock(r peer.BlockRequest) ([]byte, error) {
	state, err := m.Queue.State(r.Index)
	if err != nil {
		return nil, err
	}
	if state != StateAvailable {
		return nil, ErrNotAvailable
	}
	start := uint64(r.Index) * m.PieceLength
	size := min(m.PieceLength, m.Total-start)
	if r.Length == 0 || r.Length > peer.BlockSize || uint64(r.Begin)+uint64(r.Length) > size {
		return nil, ErrSizeNotValid
	}
	buf := make([]byte, r.Length)
	n, err := m.Store.ReadAt(buf, int64(start+uint64(r.Begin)))
	if n == len(buf) {
		return buf, nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}

func (m *Manager) reject(index uint32) ([]peer.PeerId, error) {
	culprits, err := m.Queue.Contributors(index) //strike a tutti i peer coinvolti, indipedente da chi ha consegnato il pezzo sbagliato
	if err != nil {
		return nil, err
	}
	banned := make([]peer.PeerId, 0)
	m.mu.Lock()
	for _, id := range culprits {
		m.strikes[id]++
		if m.strikes[id] >= MaxStrikes {
			banned = append(banned, id)
		}
	}
	m.mu.Unlock()
	for _, id := range banned {
		m.Queue.ReleaseAll(id)
	}
	return culprits, m.Queue.Reset(index)
}

var (
	_ PieceDownloader = (*Manager)(nil)
	_ PieceUploader   = (*Manager)(nil)
)
