package client

import (
	"context"
	"crypto/sha1"
	"errors"
	"sync"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
	"github.com/ShawQQ/nellie/internal/pool"
	"github.com/ShawQQ/nellie/internal/torrent"
	"github.com/ShawQQ/nellie/internal/tracker"
	"github.com/ShawQQ/nellie/internal/util/disk"
)

// utility per scrittura dei dati ricevuti
type progressWriter struct {
	t *Torrent
}

func (w progressWriter) WriteAt(b []byte, off int64) (int, error) {
	n, err := w.t.Files.WriteAt(b, off)
	if err == nil {
		w.t.addDownloaded(n)
	}
	return n, err
}

func (w progressWriter) ReadAt(b []byte, off int64) (int, error) {
	return w.t.Files.ReadAt(b, off)
}

// tempo announce di chiusura prima dell'uscita del programma
const farewellTimeout = 5 * time.Second

type Torrent struct {
	Client    *Client
	Name      string
	InfoHash  [sha1.Size]byte
	Total     uint64
	Meta      *torrent.TorrentMetadata
	Files     *disk.Files
	Pool      *pool.Pool
	Announcer *tracker.Announcer
	Cancel    context.CancelFunc
	done      chan struct{}

	//campi che necessitano sincronizzazione
	mu         sync.Mutex //necessario per sincronizzarsi con i worker e il pool
	state      TorrentState
	err        error
	downloaded uint64
	uploaded   uint64
}

func NewTorrent(meta *torrent.TorrentMetadata, announcer *tracker.Announcer, client *Client) (*Torrent, error) {
	t := &Torrent{
		Client:    client,
		Name:      string(meta.Info.Name),
		InfoHash:  meta.InfoHash,
		Total:     meta.TotalSize,
		Meta:      meta,
		Announcer: announcer,
		done:      make(chan struct{}),
	}
	pieces, err := piece.NewManager(meta, progressWriter{t})
	if err != nil {
		return nil, err
	}
	files, err := disk.Open(client.Cfg.DownloadDir, meta)
	if err != nil {
		return nil, err
	}
	t.Files = files
	defer func() {
		if err != nil {
			files.Close()
		}
	}()
	t.Pool, err = pool.NewPool(pool.PoolConfig{
		Pieces:           pieces,
		Uploader:         pieces,
		OnUpload:         t.addUploaded,
		Dialer:           client.Dialer,
		Handshake:        peer.NewHandshake(meta.InfoHash, client.Local.PeerId),
		NumPieces:        len(meta.Info.Pieces) / sha1.Size,
		HandshakeTimeout: client.Dialer.Timeout(),
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (t *Torrent) Done() <-chan struct{} {
	return t.done
}

// attendi fino alla fine del download
func (t *Torrent) Wait(ctx context.Context) error {
	select {
	case <-t.Done():
	case <-ctx.Done():
		return ctx.Err()
	}
	s := t.Stat() //stato attuale del torrent. Viene utilizzato t.Stat e non direttamente t.State per evitare concorrenza
	switch s.State {
	case StateCompleted:
		return nil
	case StateStopped:
		return &TorrentError{Msg: "torrent stopped"}
	default:
		return s.Err
	}
}

func (t *Torrent) run(ctx context.Context) {
	defer close(t.done)
	defer t.Cancel()
	started, err := t.download(ctx)
	if err == nil {
		err = t.Files.Sync()
	}

	err = errors.Join(err, t.Files.Close())

	//TODO: seeding
	switch {
	case err == nil:
		t.setState(StateCompleted, nil)
	case errors.Is(err, context.Canceled):
		t.setState(StateStopped, nil)
	default:
		t.setState(StateFailed, err)
	}

	if !started {
		return
	}

	farewell, cancel := context.WithTimeout(context.WithoutCancel(ctx), farewellTimeout)
	defer cancel()
	event := tracker.EventCompleted
	if err != nil {
		event = tracker.EventStopped
	}
	t.announce(farewell, event)
}

func (t *Torrent) download(ctx context.Context) (started bool, err error) {
	delay := t.Client.retryMin
	event := tracker.EventStarted
	for {
		wait := delay
		resp, err := t.announce(ctx, event)
		if err == nil {
			started = true
			event = tracker.EventNone
			before := t.Stat().Downloaded
			err = t.Pool.Run(ctx, resp.Peers)
			if err == nil {
				return started, nil
			}
			if !errors.Is(err, pool.ErrNoPeer) {
				return started, err
			}
			if t.Stat().Downloaded > before {
				delay = t.Client.retryMin
			}
			wait = max(delay, resp.MinInterval)
		}
		if ctx.Err() != nil {
			return started, ctx.Err()
		}
		t.setError(err)
		select {
		case <-ctx.Done():
			return started, ctx.Err()
		case <-time.After(wait):
		}
		delay = min(2*delay, t.Client.retryMax)
	}
}

func (t *Torrent) announce(ctx context.Context, event tracker.TrackerEvent) (*tracker.AnnounceResponse, error) {
	req, err := tracker.NewTrackerRequest(t.Meta, &t.Client.Local)
	if err != nil {
		return nil, err
	}
	stat := t.Stat()
	req.Event = event
	req.Downloaded = stat.Downloaded
	req.Uploaded = stat.Uploaded
	req.Left = t.Total - stat.Downloaded
	return t.Announcer.Announce(ctx, req)
}

// getters e setter per i campi utilizzati dai worker/pool
func (t *Torrent) setState(s TorrentState, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state = s
	t.err = err
}

func (t *Torrent) setError(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.err = err
}

func (t *Torrent) addDownloaded(n int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.downloaded += uint64(n)
	t.err = nil
}

func (t *Torrent) addUploaded(n int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.uploaded += uint64(n)
}

// stato attuale del torrent
func (t *Torrent) Stat() TorrentStat {
	t.mu.Lock()
	defer t.mu.Unlock()
	return NewTorrentStat(t)
}
