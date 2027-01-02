package pool

import (
	"time"

	"github.com/ShawQQ/nellie/internal/net/dialer"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
)

const (
	defaultMaxPeers       = 16
	defaultPipeline       = 16
	defaultRequestTimeout = 30 * time.Second
	defaultIdleTimeout    = 60 * time.Second
)

type PoolConfig struct {
	Pieces           piece.PieceDownloader
	Uploader         piece.PieceUploader
	OnUpload         func(int)
	UploadSlots      int
	Dialer           dialer.Dialer
	Handshake        *peer.Handshake
	NumPieces        int
	MaxPeers         int
	Pipeline         int
	HandshakeTimeout time.Duration
	RequestTimeout   time.Duration
	IdleTimeout      time.Duration
}
