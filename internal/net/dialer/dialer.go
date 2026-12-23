package dialer

import (
	"context"
	"net"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
)

type Dialer interface {
	DialContext(ctx context.Context, remote *peer.Peer) (net.Conn, error)
}

type TCPDialer struct {
	Timeout time.Duration
}

func (d *TCPDialer) DialContext(ctx context.Context, remote *peer.Peer) (net.Conn, error) {
	nd := net.Dialer{Timeout: d.Timeout}
	return nd.DialContext(ctx, "tcp", remote.String())
}
