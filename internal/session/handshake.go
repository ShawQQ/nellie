package session

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
)

type HandshakeState uint8

// stati possibili
const (
	HandshakeIdle HandshakeState = iota
	HandshakeConnecting
	HandshakeSending
	HandshakeReceiving
	HandshakeVerifying
	HandshakeCompleted
	HandshakeFailed
)

func (s HandshakeState) String() string {
	switch s {
	case HandshakeIdle:
		return "idle"
	case HandshakeConnecting:
		return "connecting"
	case HandshakeSending:
		return "sending"
	case HandshakeReceiving:
		return "receiving"
	case HandshakeVerifying:
		return "verifying"
	case HandshakeCompleted:
		return "completed"
	case HandshakeFailed:
		return "failed"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(s))
	}
}

func (s HandshakeState) isTerminal() bool {
	return s == HandshakeCompleted || s == HandshakeFailed
}

var transitions = map[HandshakeState]HandshakeState{
	HandshakeIdle:       HandshakeConnecting,
	HandshakeConnecting: HandshakeSending,
	HandshakeSending:    HandshakeReceiving,
	HandshakeReceiving:  HandshakeVerifying,
	HandshakeVerifying:  HandshakeCompleted,
}

const defaultTimeout = 10 * time.Second

type HandshakeConfig struct {
	Dialer  dialer.Dialer
	Self    *peer.Handshake
	Timeout time.Duration
}
type HandshakeResult struct {
	Conn   net.Conn
	Remote *peer.Handshake
}

type HandshakeMachine struct {
	Cfg       HandshakeConfig
	State     HandshakeState
	Conn      net.Conn
	Remote    *peer.Peer
	Handshake *peer.Handshake
	Context   context.Context
}

func NewHandshakeMachine(ctx context.Context, remote *peer.Peer, cfg HandshakeConfig) *HandshakeMachine {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	return &HandshakeMachine{Cfg: cfg, State: HandshakeIdle, Context: ctx, Remote: remote}
}

func (m *HandshakeMachine) Run() (*HandshakeResult, error) {
	if m.State != HandshakeIdle {
		return nil, NewHandshakeStateError(m, "machine already used")
	}
	if m.Cfg.Dialer == nil {
		return nil, NewHandshakeStateError(m, "need a valid dialer")
	}
	if m.Cfg.Self == nil {
		return nil, NewHandshakeStateError(m, "Invalid local peer")
	}
	var stopwatch func() bool
	defer func() {
		if stopwatch != nil {
			stopwatch() // rimuove la callback anche in caso di errore
		}
	}()
	for !m.State.isTerminal() {
		next, err := m.step()
		if err != nil {
			m.fail()
			return nil, err
		}
		if m.Conn != nil && stopwatch == nil {
			conn := m.Conn
			stopwatch = context.AfterFunc(m.Context, func() {
				conn.SetDeadline(time.Now())
			})
		}
		m.State = next
	}
	if stopwatch != nil && !stopwatch() {
		m.fail()
		return nil, m.Context.Err()
	}
	return &HandshakeResult{Conn: m.Conn, Remote: m.Handshake}, nil
}

func (m *HandshakeMachine) step() (HandshakeState, error) {
	switch m.State {
	case HandshakeIdle:
		err := m.Remote.Validate()
		if err != nil {
			return HandshakeFailed, err
		}
	case HandshakeConnecting:
		conn, err := m.Cfg.Dialer.DialContext(m.Context, m.Remote.String())
		if err != nil {
			return HandshakeFailed, err
		}
		m.Conn = conn
		err = m.Conn.SetDeadline(time.Now().Add(m.Cfg.Timeout))
		if err != nil {
			return HandshakeFailed, err
		}
	case HandshakeSending:
		_, err := m.Conn.Write(m.Cfg.Self.Create())
		if err != nil {
			return HandshakeFailed, err
		}
	case HandshakeReceiving:
		h, err := m.readHandshake()
		if err != nil {
			return HandshakeFailed, err
		}
		m.Handshake = h
	case HandshakeVerifying:
		err := m.Handshake.VerifyInfoHash(m.Cfg.Self.InfoHash)
		if err != nil {
			return HandshakeFailed, err
		}
		if m.Handshake.PeerId == m.Cfg.Self.PeerId { //self connection
			return HandshakeFailed, fmt.Errorf("self connection")
		}
		return HandshakeCompleted, nil
	default:
		return HandshakeFailed, fmt.Errorf("invalid state")
	}

	return transitions[m.State], nil
}

func (m *HandshakeMachine) readHandshake() (*peer.Handshake, error) {
	var first [1]byte //leggi primo byte, se non contiene "Bittorrent protocol" scarta
	_, err := io.ReadFull(m.Conn, first[:])
	if err != nil {
		return nil, NewHandshakeStateError(m, fmt.Sprintf("can't read connection, got: %s", err))
	}
	if int(first[0]) != len(peer.ProtocolString) {
		return nil, NewHandshakeStateError(m, "invalid bittorent handshake")
	}

	h := &peer.Handshake{}
	body := make([]byte, len(peer.ProtocolString)+len(h.Reserved)+len(h.InfoHash)+len(h.PeerId))
	_, err = io.ReadFull(m.Conn, body)
	if err != nil {
		return nil, NewHandshakeStateError(m, fmt.Sprintf("can't read handshake body, %s", err))
	}
	start, data := body[:len(peer.ProtocolString)], body[len(peer.ProtocolString):]
	if !bytes.Equal(start, []byte(peer.ProtocolString)) {
		return nil, NewHandshakeStateError(m, "invalid protocol string")
	}
	data = data[copy(h.Reserved[:], data):]
	data = data[copy(h.InfoHash[:], data):]
	data = data[copy(h.PeerId[:], data):]
	return h, nil
}

// cleanup state machine dopo un errore
func (m *HandshakeMachine) fail() {
	slog.Error("Handshake failed", "handshake", m)
	if m.Conn != nil {
		m.Conn.Close()
		m.Conn = nil
	}
	m.State = HandshakeFailed
}
