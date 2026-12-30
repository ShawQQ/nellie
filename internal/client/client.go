package client

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
	"github.com/ShawQQ/nellie/internal/tracker"
)

const (
	peerIdPrefix    = "nellie-" //richiesto da BEP 3
	listenPort      = 6881
	dialTimeout     = 10 * time.Second
	defaultRetryMin = 15 * time.Second
	defaultRetryMax = 5 * time.Minute
)

type Client struct {
	Cfg      ClientConfig
	Local    peer.Peer
	Dialer   dialer.Dialer
	Torrents map[[sha1.Size]byte]*Torrent
	Closed   bool
	ctx      context.Context
	cancel   context.CancelFunc
	retryMin time.Duration
	retryMax time.Duration
}

func NewClient(cfg ClientConfig) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		Cfg:    cfg,
		Dialer: newDialer(cfg.Protocol),
		Local: peer.Peer{
			PeerId: newPeerId(),
			IP:     netip.AddrFrom4([4]byte{127, 0, 0, 1}),
			Port:   listenPort,
		},

		Torrents: make(map[[20]byte]*Torrent),
		ctx:      ctx,
		cancel:   cancel,
		retryMin: defaultRetryMin,
		retryMax: defaultRetryMax,
	}
}

func (c *Client) Add(path string) (*Torrent, error) {
	meta, err := torrent.ParseFile(path)
	if err != nil {
		return nil, err
	}
	announcer, err := tracker.NewAnnouncer(meta)
	if err != nil {
		return nil, err
	}
	if c.Closed {
		return nil, ErrClientClosed
	}
	_, ok := c.Torrents[meta.InfoHash]
	if ok {
		return nil, ErrClientDuplicateTorrent
	}
	t, err := NewTorrent(meta, announcer, c)
	if err != nil {
		return nil, err
	}
	c.Torrents[meta.InfoHash] = t
	ctx, cancel := context.WithCancel(c.ctx)
	t.Cancel = cancel
	go t.run(ctx)
	return t, nil
}

// rimuove il torrent da questo client, ma non rimuove i file da disco
func (c *Client) Remove(infoHash [sha1.Size]byte) error {
	t, ok := c.Torrents[infoHash]
	if !ok {
		slog.Warn("requested invalid info hash", "info_hash", infoHash)
		return &ClientError{Msg: fmt.Sprintf("torrent with info hash %s not found", infoHash)}
	}
	delete(c.Torrents, infoHash)
	t.Cancel()
	<-t.Done()
	return nil
}

func (c *Client) Close() error {
	c.Closed = true
	c.cancel()
	for _, t := range c.Torrents {
		<-t.Done()
	}
	return nil
}

func newDialer(p ClientProtocol) dialer.Dialer {
	switch p {
	case ProtocolTCP:
		return dialer.NewTCPDialer(dialTimeout)
	default: //fallback per protocolli ancora non implementati
		return dialer.NewTCPDialer(dialTimeout)
	}
}

// genera un id random con prefisso fisso
func newPeerId() peer.PeerId {
	var id peer.PeerId
	n := copy(id[:], peerIdPrefix)
	copy(id[n:], rand.Text())
	return id
}
