package pool

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/session"
)

type Pool struct {
	Config      PoolConfig
	uploadSlots chan struct{}
}

func NewPool(cfg PoolConfig) (*Pool, error) {
	if cfg.Pieces == nil || cfg.Dialer == nil || cfg.Handshake == nil || cfg.NumPieces <= 0 {
		return nil, &PoolError{Msg: "invalid config for pool"}
	}
	if cfg.MaxPeers <= 0 {
		cfg.MaxPeers = defaultMaxPeers
	}
	if cfg.Pipeline <= 0 {
		cfg.Pipeline = defaultPipeline
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultRequestTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	slog.Info("Created new pool", "pool_config", cfg)
	return &Pool{
		Config:      cfg,
		uploadSlots: make(chan struct{}, cfg.UploadSlots),
	}, nil
}

func (p *Pool) Run(ctx context.Context, peers []peer.Peer) error {
	run, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	go func() {
		select {
		case <-p.Config.Pieces.Done():
			abort(nil)
		case <-run.Done():
		}
	}()

	slots := make(chan struct{}, p.Config.MaxPeers)
	seen := make(map[string]bool)
	done := false
	var wg sync.WaitGroup
	for _, remote := range peers {
		if seen[remote.String()] {
			continue
		}
		seen[remote.String()] = true
		select {
		case slots <- struct{}{}:
		case <-run.Done():
			done = true
		}
		if run.Err() != nil || done {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			p.serve(run, abort, remote)
		})
	}
	wg.Wait()

	select {
	case <-p.Config.Pieces.Done():
		return nil
	default:
	}
	cause := context.Cause(run)
	if cause != nil {
		return cause
	}
	slog.ErrorContext(ctx, "No peer available")
	return ErrNoPeer
}

func (p *Pool) serve(ctx context.Context, abort context.CancelCauseFunc, remote peer.Peer) error {
	res, err := session.NewHandshakeMachine(ctx, &remote, session.HandshakeConfig{
		Dialer:  p.Config.Dialer,
		Self:    p.Config.Handshake,
		Timeout: p.Config.HandshakeTimeout,
	}).Run()
	if err != nil {
		return err
	}
	conn := res.Conn
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() {
		slog.InfoContext(ctx, "Peer connection closed")
		conn.Close()
	})
	defer stop()
	err = conn.SetDeadline(time.Time{})
	if err != nil {
		return err
	}

	remote.PeerId = res.Remote.PeerId
	w := &worker{
		pool:     p,
		remote:   &remote,
		conn:     conn,
		abort:    abort,
		choked:   true, //BEP 3, si parte da choked
		inflight: make(map[peer.BlockRequest]bool),
	}
	return w.run(ctx)
}
