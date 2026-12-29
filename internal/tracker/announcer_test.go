package tracker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/torrent"
)

// callLog registra l'ordine in cui vengono contattati i tracker
type callLog struct {
	mu    sync.Mutex
	names []string
}

func (l *callLog) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.names)
}

// server avvia un finto tracker che registra la chiamata ed esegue handler
func (l *callLog) server(t *testing.T, name string, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.names = append(l.names, name)
		l.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/announce"
}

func respondWith(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) }
}

func TestNewAnnouncer(t *testing.T) {
	type list = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]

	tests := []struct {
		name     string
		announce string
		list     list
		want     []string
		wantErr  bool
	}{
		{name: "announce only", announce: "http://a/announce", want: []string{"http://a/announce"}},
		{
			name:     "announce-list in tier order",
			announce: "http://ignored/announce",
			list:     list{{"http://a/announce", "udp://b:1"}, {"http://c/announce"}},
			want:     []string{"http://a/announce", "udp://b:1", "http://c/announce"},
		},
		{name: "announce-list without announce", list: list{{"http://a/announce"}}, want: []string{"http://a/announce"}},
		{name: "no tracker", wantErr: true},
		{name: "only empty urls", list: list{{}, {""}}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &torrent.TorrentMetadata{
				Announce:     tt.announce,
				AnnounceList: tt.list,
				Info:         torrent.TorrentInfo{Name: "file.bin"},
			}
			a, err := NewAnnouncer(m)

			if tt.wantErr {
				var te *TrackerError
				if !errors.As(err, &te) {
					t.Fatalf("expected *TrackerError, got %v", err)
				}
				if a != nil || !strings.Contains(te.Msg, "file.bin") {
					t.Fatalf("announcer %+v, message %q", a, te.Msg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(a.Urls, tt.want) {
				t.Fatalf("Urls = %q, want %q", a.Urls, tt.want)
			}
		})
	}
}

func TestAnnouncerFallback(t *testing.T) {
	ok := string(httpOKBody(compactV4))
	working := func(t *testing.T, l *callLog, name string) string { return l.server(t, name, respondWith(ok)) }
	failing := func(t *testing.T, l *callLog, name string) string {
		return l.server(t, name, respondWith("d14:failure reason2:noe"))
	}
	garbage := func(t *testing.T, l *callLog, name string) string {
		return l.server(t, name, respondWith("<html>nope</html>"))
	}
	dead := func(t *testing.T, _ *callLog, _ string) string { return deadURL(t) }
	unsupported := func(*testing.T, *callLog, string) string { return "ftp://tracker.example.com/announce" }

	type factory = func(*testing.T, *callLog, string) string
	tests := []struct {
		name     string
		trackers []factory //chiamati a, b, c in ordine
		want     []string  //tracker HTTP contattati
	}{
		{name: "first answer wins", trackers: []factory{working, working}, want: []string{"a"}},
		{name: "after failure reason", trackers: []factory{failing, working, working}, want: []string{"a", "b"}},
		{name: "after malformed body", trackers: []factory{garbage, working}, want: []string{"a", "b"}},
		{name: "after unreachable tracker", trackers: []factory{dead, working}, want: []string{"b"}},
		{name: "after unsupported scheme", trackers: []factory{unsupported, working}, want: []string{"b"}},
		{name: "after many failures", trackers: []factory{failing, dead, working}, want: []string{"a", "c"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l callLog
			a := &Announcer{}
			for i, f := range tt.trackers {
				a.Urls = append(a.Urls, f(t, &l, string(rune('a'+i))))
			}
			resp, err := a.Announce(context.Background(), validRequest())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got, want := peerStrings(resp.Peers), []string{"127.0.0.1:6881"}; !slices.Equal(got, want) {
				t.Errorf("peers = %v, want %v", got, want)
			}
			if got := l.get(); !slices.Equal(got, tt.want) {
				t.Errorf("got calls %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAnnouncerAllFail(t *testing.T) {
	a := &Announcer{Urls: []string{
		newTrackerServer(t, http.StatusOK, []byte("d14:failure reason5:firste")),
		"ftp://tracker.example.com/announce",
		newTrackerServer(t, http.StatusOK, []byte("d14:failure reason6:seconde")),
	}}
	resp, err := a.Announce(context.Background(), validRequest())
	if resp != nil {
		t.Fatalf("unexpected response: %+v", resp)
	}
	var te *TrackerError
	if !errors.As(err, &te) {
		t.Fatalf("expected *TrackerError, got %v", err)
	}
	//l'errore raccoglie il motivo di ogni tracker
	for _, want := range []string{"first", "unsupported scheme", "second"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestAnnouncerCancelledBefore(t *testing.T) {
	var l callLog
	a := &Announcer{Urls: []string{l.server(t, "a", respondWith(string(httpOKBody(compactV4))))}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := a.Announce(ctx, validRequest()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context canceled", err)
	}
	if got := l.get(); len(got) != 0 {
		t.Fatalf("got calls %v, want none", got)
	}
}

func TestAnnouncerCancelledDuring(t *testing.T) {
	var l callLog
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	//il primo tracker annulla il contesto e non risponde
	hanging := func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	a := &Announcer{Urls: []string{
		l.server(t, "a", hanging),
		l.server(t, "b", respondWith(string(httpOKBody(compactV4)))),
	}}

	if _, err := a.Announce(ctx, validRequest()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context canceled", err)
	}
	if got, want := l.get(), []string{"a"}; !slices.Equal(got, want) {
		t.Fatalf("got calls %v, want %v", got, want)
	}
}
