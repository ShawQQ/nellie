package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/piece"
	"github.com/ShawQQ/nellie/internal/pool"
	"github.com/ShawQQ/nellie/internal/torrent"
	"github.com/ShawQQ/nellie/internal/tracker"
	"github.com/ShawQQ/nellie/internal/util/disk"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))

	exitVal := m.Run()
	os.Exit(exitVal)
}

// torrent non avviato, per testare i singoli metodi
func newIdleTorrent(t *testing.T, announce string) *Torrent {
	t.Helper()
	c := newTestClient(t)
	m := testMetadata(t, announce)
	a, err := tracker.NewAnnouncer(m)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tr, err := NewTorrent(m, a, c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Cleanup(func() { tr.Files.Close() })
	return tr
}

func addTorrent(t *testing.T, c *Client, announce string) *Torrent {
	t.Helper()
	tr, err := c.Add(torrentFile(t, announce, testName))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return tr
}

// Wait con un limite di tempo
func wait(t *testing.T, tr *Torrent) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := tr.Wait(ctx)
	if ctx.Err() != nil {
		t.Fatalf("torrent not done, stat: %+v", tr.Stat())
	}
	return err
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// tracker che annuncia un solo seeder con il comportamento indicato
func seededTracker(t *testing.T, b behavior) (*fakeTracker, <-chan struct{}) {
	t.Helper()
	addr, requested := newSeeder(t, testMetadata(t, "http://a/announce").InfoHash, b)
	return newFakeTracker(t, always(peersBody(addr))), requested
}

func TestNewTorrent(t *testing.T) {
	tr := newIdleTorrent(t, "http://127.0.0.1:1/announce")

	if tr.Name != testName || tr.Total != testTotal || tr.InfoHash != tr.Meta.InfoHash {
		t.Errorf("unexpected torrent: name %q, total %d, info hash %x", tr.Name, tr.Total, tr.InfoHash)
	}
	if tr.Files == nil || tr.Announcer == nil || tr.Pool == nil {
		t.Fatalf("torrent not initialized: %+v", tr)
	}
	cfg := tr.Pool.Config
	if cfg.NumPieces != 3 {
		t.Errorf("NumPieces = %d, want 3", cfg.NumPieces)
	}
	if cfg.Handshake.InfoHash != tr.InfoHash || cfg.Handshake.PeerId != tr.Client.Local.PeerId {
		t.Errorf("unexpected handshake: %+v", cfg.Handshake)
	}
	if cfg.Dialer != &tr.Client.Dialer || cfg.HandshakeTimeout != dialTimeout {
		t.Errorf("dialer of the client not used")
	}
	if s := tr.Stat(); s.State != StateDownloading || s.Downloaded != 0 || s.Err != nil {
		t.Errorf("unexpected stat: %+v", s)
	}
	if isDone(tr) {
		t.Error("torrent already done")
	}
}

func TestNewTorrentInvalid(t *testing.T) {
	tests := map[string]struct {
		setup func(m *torrent.TorrentMetadata)
		check func(err error) bool
	}{
		"empty content": {
			setup: func(m *torrent.TorrentMetadata) { m.TotalSize = 0 },
			check: func(err error) bool {
				var pe *piece.PieceError
				return errors.As(err, &pe)
			},
		},
		"no piece length": {
			setup: func(m *torrent.TorrentMetadata) { m.Info.PieceLength = 0 },
			check: func(err error) bool {
				var pe *piece.PieceError
				return errors.As(err, &pe)
			},
		},
		"no hashes": {
			setup: func(m *torrent.TorrentMetadata) { m.Info.Pieces = "" },
			check: func(err error) bool {
				var pe *pool.PoolError
				return errors.As(err, &pe)
			},
		},
		"duplicated file": {
			setup: func(m *torrent.TorrentMetadata) {
				f := torrent.TorrentInfoFiles{Length: 1, Path: []bencode.BencodeString{"a"}}
				m.Info.Files = []torrent.TorrentInfoFiles{f, f}
			},
			check: func(err error) bool {
				var de *disk.DiskError
				return errors.As(err, &de)
			},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newTestClient(t)
			m := testMetadata(t, "http://a/announce")
			tt.setup(m)
			tr, err := NewTorrent(m, &tracker.Announcer{}, c)
			if tr != nil || err == nil {
				t.Fatalf("NewTorrent() = %v, %v, want an error", tr, err)
			}
			if !tt.check(err) {
				t.Fatalf("unexpected error type %T: %v", err, err)
			}
		})
	}
}

func TestProgressWriter(t *testing.T) {
	tr := newIdleTorrent(t, "http://127.0.0.1:1/announce")
	w := progressWriter{tr}
	tr.setError(errors.New("temporary"))

	if _, err := w.WriteAt([]byte("abc"), testTotal); err == nil {
		t.Fatal("out of bounds: expected an error")
	}
	if s := tr.Stat(); s.Downloaded != 0 || s.Err == nil {
		t.Fatalf("failed write changed the stat: %+v", s)
	}
	n, err := w.WriteAt([]byte("abc"), 1)
	if n != 3 || err != nil {
		t.Fatalf("WriteAt() = %d, %v", n, err)
	}
	//un progresso cancella l'ultimo errore temporaneo
	if s := tr.Stat(); s.Downloaded != 3 || s.Err != nil {
		t.Fatalf("unexpected stat: %+v", s)
	}
	buf := make([]byte, 3)
	if _, err := tr.Files.ReadAt(buf, 1); err != nil || string(buf) != "abc" {
		t.Fatalf("got %q, %v, want abc", buf, err)
	}
}

func TestTorrentConcurrentAccess(t *testing.T) {
	tr := &Torrent{}
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			tr.addDownloaded(2)
			tr.setError(errors.New("temporary"))
			tr.Stat()
		})
	}
	wg.Wait()
	if got := tr.Stat().Downloaded; got != 100 {
		t.Fatalf("downloaded = %d, want 100", got)
	}
}

func TestTorrentStat(t *testing.T) {
	cause := errors.New("boom")
	tr := &Torrent{Name: "name", Total: 10}
	tr.addDownloaded(4)
	tr.setState(StateFailed, cause)

	want := TorrentStat{Name: "name", Total: 10, Downloaded: 4, State: StateFailed, Err: cause}
	if got := tr.Stat(); got != want {
		t.Fatalf("Stat() = %+v, want %+v", got, want)
	}
}

func TestTorrentWait(t *testing.T) {
	cause := errors.New("boom")
	tests := map[string]struct {
		state TorrentState
		err   error
		check func(err error) bool
	}{
		"completed": {state: StateCompleted, check: func(err error) bool { return err == nil }},
		"stopped": {state: StateStopped, check: func(err error) bool {
			var te *TorrentError
			return errors.As(err, &te)
		}},
		"failed": {state: StateFailed, err: cause, check: func(err error) bool { return errors.Is(err, cause) }},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tr := &Torrent{done: make(chan struct{})}
			tr.setState(tt.state, tt.err)
			close(tr.done)
			if err := tr.Wait(context.Background()); !tt.check(err) {
				t.Fatalf("Wait() = %v", err)
			}
		})
	}
}

func TestTorrentWaitCancelled(t *testing.T) {
	tr := &Torrent{done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tr.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context canceled", err)
	}
}

func TestTorrentAnnounce(t *testing.T) {
	tests := map[string]struct {
		event      tracker.TrackerEvent
		downloaded int
		wantEvent  string
	}{
		"started":   {event: tracker.EventStarted, wantEvent: "started"},
		"periodic":  {event: tracker.EventNone, downloaded: 100},
		"stopped":   {event: tracker.EventStopped, downloaded: 100, wantEvent: "stopped"},
		"completed": {event: tracker.EventCompleted, downloaded: testTotal, wantEvent: "completed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ft := newFakeTracker(t, always(peersBody()))
			tr := newIdleTorrent(t, ft.url)
			tr.addDownloaded(tt.downloaded)

			if _, err := tr.announce(context.Background(), tt.event); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			q := ft.calls()[0]
			want := map[string]string{
				"info_hash":  string(tr.InfoHash[:]),
				"peer_id":    string(tr.Client.Local.PeerId[:]),
				"port":       "6881",
				"event":      tt.wantEvent,
				"downloaded": strconv.Itoa(tt.downloaded),
				"left":       strconv.Itoa(testTotal - tt.downloaded),
			}
			for k, v := range want {
				if q.Get(k) != v {
					t.Errorf("param %s = %q, want %q", k, q.Get(k), v)
				}
			}
		})
	}
}

func TestTorrentAnnounceInvalidRequest(t *testing.T) {
	ft := newFakeTracker(t, always(peersBody()))
	tr := newIdleTorrent(t, ft.url)
	tr.Client.Local.Port = 0

	var pe *peer.PeerError
	if _, err := tr.announce(context.Background(), tracker.EventStarted); !errors.As(err, &pe) {
		t.Fatalf("expected *peer.PeerError, got %v", err)
	}
	if n := len(ft.calls()); n != 0 {
		t.Fatalf("tracker contacted %d times", n)
	}
}

func TestTorrentDownload(t *testing.T) {
	ft, _ := seededTracker(t, honest)
	c := newTestClient(t)
	tr := addTorrent(t, c, ft.url)

	if err := wait(t, tr); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
	if s := tr.Stat(); s.State != StateCompleted || s.Downloaded != testTotal || s.Err != nil {
		t.Errorf("unexpected stat: %+v", s)
	}
	got, err := os.ReadFile(filepath.Join(c.Cfg.DownloadDir, testName))
	if err != nil || !bytes.Equal(got, testContent()) {
		t.Fatalf("downloaded content differs, err %v", err)
	}
	calls := ft.calls()
	if len(calls) != 2 {
		t.Fatalf("got %d announces, want start and farewell", len(calls))
	}
	if q := calls[0]; q.Get("event") != "started" || q.Get("downloaded") != "0" || q.Get("left") != strconv.Itoa(testTotal) {
		t.Errorf("unexpected first announce: %v", q)
	}
}

// BEP 3: al termine del download va inviato l'evento completed
func TestTorrentAnnouncesCompleted(t *testing.T) {
	ft, _ := seededTracker(t, honest)
	tr := addTorrent(t, newTestClient(t), ft.url)
	if err := wait(t, tr); err != nil {
		t.Fatalf("Wait() = %v", err)
	}

	calls := ft.calls()
	q := calls[len(calls)-1]
	if q.Get("downloaded") != strconv.Itoa(testTotal) || q.Get("left") != "0" {
		t.Errorf("unexpected counters: downloaded %s, left %s", q.Get("downloaded"), q.Get("left"))
	}
	if got := q.Get("event"); got != "completed" {
		t.Fatalf("farewell event = %q, want completed", got)
	}
}

func TestTorrentAnnounceError(t *testing.T) {
	ft := newFakeTracker(t, always([]byte(failureBody)))
	c := newTestClient(t)
	c.retryMin, c.retryMax = time.Hour, time.Hour
	tr := addTorrent(t, c, ft.url)

	waitFor(t, "the announce error", func() bool { return tr.Stat().Err != nil })
	s := tr.Stat()
	var te *tracker.TrackerError
	if s.State != StateDownloading || !errors.As(s.Err, &te) {
		t.Fatalf("unexpected stat: %+v", s)
	}
	//l'annullamento interrompe anche l'attesa tra due tentativi
	if err := c.Remove(tr.InfoHash); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s := tr.Stat(); s.State != StateStopped || s.Err != nil {
		t.Errorf("unexpected stat: %+v", s)
	}
	//il tracker non ha mai risposto: nessun announce di chiusura
	if n := len(ft.calls()); n != 1 {
		t.Errorf("got %d announces, want 1", n)
	}
}

func TestTorrentRetries(t *testing.T) {
	tests := map[string]struct {
		body   string //risposta delle prime due richieste
		events []string
	}{
		//finché il tracker non accetta l'announce l'evento resta started
		"tracker failure": {body: failureBody, events: []string{"started", "started", "started"}},
		"no peers":        {body: string(peersBody()), events: []string{"started", "", ""}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			addr, _ := newSeeder(t, testMetadata(t, "http://a/announce").InfoHash, honest)
			ft := newFakeTracker(t, func(n int) []byte {
				if n < 2 {
					return []byte(tt.body)
				}
				return peersBody(addr)
			})
			tr := addTorrent(t, newTestClient(t), ft.url)

			if err := wait(t, tr); err != nil {
				t.Fatalf("Wait() = %v", err)
			}
			if s := tr.Stat(); s.Err != nil {
				t.Errorf("temporary error not cleared: %v", s.Err)
			}
			//l'ultima richiesta è quella di chiusura
			got := ft.events()
			if len(got) != 4 || !slices.Equal(got[:3], tt.events) {
				t.Fatalf("got events %q, want %q and the farewell", got, tt.events)
			}
		})
	}
}

// senza peer il torrent riprova, ma il problema deve essere visibile in Stat
func TestTorrentReportsNoPeer(t *testing.T) {
	ft := newFakeTracker(t, always(peersBody()))
	c := newTestClient(t)
	c.retryMin, c.retryMax = time.Hour, time.Hour
	tr := addTorrent(t, c, ft.url)

	waitFor(t, "the first announce", func() bool { return len(ft.calls()) == 1 })
	deadline := time.Now().Add(500 * time.Millisecond)
	for tr.Stat().Err == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s := tr.Stat(); s.State != StateDownloading || !errors.Is(s.Err, pool.ErrNoPeer) {
		t.Fatalf("state %s, err %v, want %s with %v", s.State, s.Err, StateDownloading, pool.ErrNoPeer)
	}
}

func TestTorrentBackoff(t *testing.T) {
	ft := newFakeTracker(t, always([]byte(failureBody)))
	c := newTestClient(t)
	c.retryMin, c.retryMax = 20*time.Millisecond, 40*time.Millisecond
	addTorrent(t, c, ft.url)

	waitFor(t, "8 announces", func() bool { return len(ft.calls()) >= 8 })
	for i, gap := range ft.gaps()[:7] {
		want := c.retryMax
		if i == 0 {
			want = c.retryMin
		}
		//senza il limite di retryMax le ultime attese supererebbero i 500ms
		if gap < want || gap > 500*time.Millisecond {
			t.Errorf("wait %d = %v, want about %v", i, gap, want)
		}
	}
}

func TestTorrentBackoffResetsAfterProgress(t *testing.T) {
	const failures = 6
	hash := testMetadata(t, "http://a/announce").InfoHash
	broken, _ := newSeeder(t, hash, partial)
	good, _ := newSeeder(t, hash, honest)
	ft := newFakeTracker(t, func(n int) []byte {
		switch {
		case n < failures:
			return []byte(failureBody)
		case n == failures:
			return peersBody(broken)
		default:
			return peersBody(good)
		}
	})
	c := newTestClient(t)
	c.retryMin, c.retryMax = 20*time.Millisecond, time.Minute
	tr := addTorrent(t, c, ft.url)

	if err := wait(t, tr); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
	//dopo sei fallimenti l'attesa sarebbe di 1.28s, il progresso la riporta a retryMin
	if gap := ft.gaps()[failures]; gap > 640*time.Millisecond {
		t.Errorf("wait after progress = %v, want about %v", gap, c.retryMin)
	}
	q := ft.calls()[failures+1]
	downloaded, _ := strconv.Atoi(q.Get("downloaded"))
	left, _ := strconv.Atoi(q.Get("left"))
	if downloaded <= 0 || downloaded >= testTotal || downloaded+left != testTotal {
		t.Errorf("unexpected counters after partial download: downloaded %d, left %d", downloaded, left)
	}
}

func TestTorrentMinInterval(t *testing.T) {
	ft := newFakeTracker(t, always([]byte("d8:intervali60e12:min intervali1e5:peers0:e")))
	addTorrent(t, newTestClient(t), ft.url)

	waitFor(t, "2 announces", func() bool { return len(ft.calls()) >= 2 })
	if gap := ft.gaps()[0]; gap < time.Second {
		t.Fatalf("announced again after %v, min interval is 1s", gap)
	}
}

func TestTorrentStopDuringDownload(t *testing.T) {
	ft, requested := seededTracker(t, stalled)
	c := newTestClient(t)
	tr := addTorrent(t, c, ft.url)

	select {
	case <-requested:
	case <-time.After(3 * time.Second):
		t.Fatal("download not started")
	}
	if err := c.Remove(tr.InfoHash); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s := tr.Stat(); s.State != StateStopped || s.Err != nil {
		t.Errorf("unexpected stat: %+v", s)
	}
	if got, want := ft.events(), []string{"started", "stopped"}; !slices.Equal(got, want) {
		t.Errorf("got events %q, want %q", got, want)
	}
}

func TestTorrentDiskFailure(t *testing.T) {
	addr, _ := newSeeder(t, testMetadata(t, "http://a/announce").InfoHash, honest)
	c := newTestClient(t)
	path := filepath.Join(c.Cfg.DownloadDir, testName)
	//il file viene sostituito da una cartella prima di ricevere i dati
	ft := newFakeTracker(t, func(n int) []byte {
		if n == 0 {
			if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o755)); err != nil {
				t.Errorf("can't break the file: %v", err)
			}
		}
		return peersBody(addr)
	})
	tr := addTorrent(t, c, ft.url)

	var se *piece.PieceStorageError
	if err := wait(t, tr); !errors.As(err, &se) {
		t.Fatalf("expected *piece.PieceStorageError, got %v", err)
	}
	if s := tr.Stat(); s.State != StateFailed || s.Downloaded != 0 {
		t.Errorf("unexpected stat: %+v", s)
	}
	if got, want := ft.events(), []string{"started", "stopped"}; !slices.Equal(got, want) {
		t.Errorf("got events %q, want %q", got, want)
	}
}
