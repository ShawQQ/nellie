package pool

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
	"github.com/ShawQQ/nellie/internal/session"
)

const (
	keepAliveInterval = 90 * time.Second
	readTimeout       = 3 * time.Minute
)

type worker struct {
	pool           *Pool
	remote         *peer.Peer
	conn           net.Conn
	abort          context.CancelCauseFunc
	choked         bool
	interested     bool
	peerInterested bool
	unchoking      bool
	haveCursor     int
	inflight       map[peer.BlockRequest]bool
	out            *OutQueue
	since          time.Time
	lastSend       time.Time
	lastRequest    time.Time
	slotRetry      time.Time
}

func (w *worker) String() string {
	return fmt.Sprintf("Worker for remote %s", w.remote)
}

func (w *worker) run(ctx context.Context) error {
	first, err := w.firstMessage()
	if err != nil {
		return err
	}
	err = w.register(first)
	if err != nil {
		return err
	}
	defer w.pool.Config.Pieces.Leave(w.remote.PeerId)
	if first.ID != peer.MsgBitfield {
		err := w.handle(first)
		if err != nil {
			return err
		}
	}
	messages := make(chan *peer.Message)
	readErr := make(chan error, 1)
	quit := make(chan struct{})
	defer close(quit)
	go w.read(messages, readErr, quit)

	cfg := w.pool.Config
	tick := time.NewTicker(max(time.Millisecond, min(time.Second, cfg.RequestTimeout/4, cfg.IdleTimeout/4)))
	defer tick.Stop()
	w.since = time.Now()
	w.lastSend = time.Now()

	for {
		wait, err := w.request()
		if errors.Is(err, piece.ErrCompleted) {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case m := <-messages:
			err = w.handle(m)
		case err = <-readErr:
		case <-wait:
		case <-tick.C:
			err = w.check()
		case <-cfg.Pieces.Done():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
		if err != nil {
			return err
		}
	}
}

func (w *worker) firstMessage() (*peer.Message, error) {
	err := w.conn.SetReadDeadline(time.Now().Add(w.pool.Config.IdleTimeout))
	if err != nil {
		return nil, err
	}
	for {
		m, err := session.ReadMessage(w.conn)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, &PoolError{Msg: "no message after handshake"}
		}
		if err != nil {
			return nil, err
		}
		if !m.KeepAlive {
			return m, nil
		}
	}
}

// il primo messaggio dello scambio è il bitfield: registralo sul peer di questo worker
// il bitfield potrebbe essere vuoto, in quel caso il peer parte senza pezzi disponibili
func (w *worker) register(first *peer.Message) error {
	n := w.pool.Config.NumPieces
	w.remote.Bitfield = *peer.NewBitfield(n)
	if first.ID == peer.MsgBitfield {
		b := first.ToBitfield()
		err := b.SetNumPieces(n)
		if err != nil {
			return err
		}
		w.remote.Bitfield = *b
	}
	slog.Info("Added peer for worker", "worker", w, "peer", w.remote.PeerId)
	return w.pool.Config.Pieces.Join(w.remote)
}

func (w *worker) have(index uint32) error {
	err := w.pool.Config.Pieces.Have(w.remote.PeerId, index)
	if err != nil {
		return err
	}
	w.remote.Bitfield.SetPiece(int(index))
	return nil
}

func (w *worker) read(messages chan<- *peer.Message, readErr chan<- error, quit <-chan struct{}) {
	for {
		err := w.conn.SetReadDeadline(time.Now().Add(readTimeout))
		if err != nil {
			readErr <- err
			return
		}
		m, err := session.ReadMessage(w.conn)
		if err != nil {
			readErr <- err
			return
		}
		select {
		case messages <- m:
		case <-quit:
			return
		}
	}
}

func (w *worker) send(m *peer.Message) error {
	err := w.conn.SetWriteDeadline(time.Now().Add(w.pool.Config.RequestTimeout))
	if err != nil {
		return err
	}
	w.lastSend = time.Now()
	return session.WriteMessage(w.conn, m)
}

func (w *worker) request() (<-chan struct{}, error) {
	pieces := w.pool.Config.Pieces
	if pieces.Banned(w.remote.PeerId) {
		return nil, ErrBannedPeer
	}
	if !w.interested && pieces.Interesting(w.remote.PeerId) {
		w.interested = true
		err := w.send(peer.NewInterestedMessage())
		if err != nil {
			return nil, err
		}
	}
	free := w.pool.Config.Pipeline - len(w.inflight)
	if w.choked || !w.interested || free <= 0 {
		return nil, nil
	}
	reqs, wait, err := pieces.Next(w.remote.PeerId, free)
	if err != nil {
		return nil, err
	}
	if len(w.inflight) == 0 && len(reqs) > 0 {
		w.since = time.Now()
	}
	for _, r := range reqs {
		w.inflight[r] = true
		err = w.send(peer.NewRequestMessage(&r))
		if err != nil {
			return nil, err
		}
	}
	if len(reqs) == free {
		return nil, nil
	}
	return wait, nil
}

func (w *worker) check() error {
	cfg := w.pool.Config
	stalled := time.Since(w.since)
	if len(w.inflight) > 0 {
		if stalled > cfg.RequestTimeout {
			return &PoolError{Msg: fmt.Sprintf("request time out for worker %s", w)}
		}
	} else if stalled > cfg.IdleTimeout && (w.choked || !cfg.Pieces.Interesting(w.remote.PeerId)) {
		return &PoolError{Msg: fmt.Sprintf("worker %s got idle peer, choked or without pieces", w)}
	}
	if time.Since(w.lastSend) > keepAliveInterval {
		return w.send(peer.NewKeepAlive())
	}
	return nil
}

func (w *worker) handle(m *peer.Message) error {
	if m.KeepAlive {
		return nil
	}
	pieces := w.pool.Config.Pieces
	id := w.remote.PeerId
	switch m.ID {
	case peer.MsgChoke:
		if !w.choked {
			w.choked = true
			w.since = time.Now()
			pieces.Release(id)
			clear(w.inflight)
		}
	case peer.MsgUnchoke:
		if w.choked {
			w.choked = false
			w.since = time.Now()
		}
	case peer.MsgHave:
		return w.have(m.ToHave())
	case peer.MsgBitfield:
		return w.handleBitfield(m.ToBitfield())
	case peer.MsgPiece:
		block, err := m.ToBlock()
		if err != nil {
			return err
		}
		return w.handleBlock(block)
	}
	return nil
}

func (w *worker) handleBitfield(b *peer.Bitfield) error {
	n := w.pool.Config.NumPieces
	err := b.SetNumPieces(n)
	if err != nil {
		return err
	}
	count := 0
	for i := range n {
		if !b.HasPiece(i) {
			continue
		}
		err = w.have(uint32(i))
		if err != nil {
			return err
		}
		count++
	}
	return nil
}

func (w *worker) handleBlock(b *peer.Block) error {
	culprits, err := w.pool.Config.Pieces.Deliver(w.remote.PeerId, b)
	if errors.Is(err, piece.ErrNotRequested) {
		return nil
	}
	if errors.Is(err, piece.ErrStoreFailed) {
		w.abort(err)
	}
	if err != nil {
		return err
	}
	delete(w.inflight, peer.BlockRequest{Index: b.Index, Begin: b.Begin, Length: uint32(len(b.Data))})
	if len(culprits) > 0 && w.pool.Config.Pieces.Banned(w.remote.PeerId) {
		return ErrBannedPeer
	}
	return nil
}
