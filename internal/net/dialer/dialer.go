package dialer

import (
	"context"
	"net"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
)

type Dialer interface {
	DialContext(ctx context.Context, remote *peer.Peer) (net.Conn, error)
	Timeout() time.Duration
}

type TCPDialer struct {
	timeout time.Duration
}

func NewTCPDialer(timeout time.Duration) *TCPDialer {
	return &TCPDialer{timeout: timeout}
}
func (d *TCPDialer) Timeout() time.Duration {
	return d.timeout
}

func (d *TCPDialer) DialContext(ctx context.Context, remote *peer.Peer) (net.Conn, error) {
	nd := net.Dialer{Timeout: d.Timeout()}
	return nd.DialContext(ctx, "tcp", remote.String())
}
