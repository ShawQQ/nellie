package tracker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewHTTPTracker(t *testing.T) {
	tests := []struct {
		name     string
		announce string
		wantErr  bool
	}{
		// --- casi validi ---
		{name: "http", announce: "http://tracker.example.com/announce"},
		{name: "https with port", announce: "https://tracker.example.com:443/announce"},
		{name: "uppercase scheme", announce: "HTTP://tracker.example.com/announce"},

		// --- non validi ---
		{name: "udp scheme", announce: "udp://tracker.example.com:6969", wantErr: true},
		{name: "ftp scheme", announce: "ftp://tracker.example.com/announce", wantErr: true},
		{name: "no scheme", announce: "tracker.example.com/announce", wantErr: true},
		{name: "malformed url", announce: "://bad", wantErr: true},
		{name: "empty", announce: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := NewHTTPTracker(tt.announce, http.DefaultClient)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var te *TrackerError
				if !errors.As(err, &te) {
					t.Fatalf("expected *TrackerError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, ok := tr.(*HTTPTracker); !ok {
				t.Fatalf("expected *HTTPTracker, got %T", tr)
			}
		})
	}
}

func TestNewHTTPTrackerFromURL(t *testing.T) {
	tr, err := NewHTTPTrackerFromURL("http://tracker.example.com/announce")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := tr.(*HTTPTracker).Client.Timeout; got != defaultTimeout {
		t.Fatalf("timeout = %v, want %v", got, defaultTimeout)
	}
}

func TestHTTPTrackerAnnounceInvalidRequest(t *testing.T) {
	tests := []struct {
		name   string
		nilReq bool
		mutate func(r *TrackerRequest)
	}{
		{name: "nil request", nilReq: true},
		{name: "empty info hash", mutate: func(r *TrackerRequest) { r.InfoHash = [20]byte{} }},
		{name: "unspecified peer ip", mutate: func(r *TrackerRequest) { r.Peer.IP = netip.IPv4Unspecified() }},
		{name: "negative numwant", mutate: func(r *TrackerRequest) { r.NumWant = -1 }},
	}

	tr, err := NewHTTPTracker("http://127.0.0.1:1/announce", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			if tt.nilReq {
				req = nil
			} else {
				tt.mutate(req)
			}
			if _, err := tr.Announce(context.Background(), req); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestHTTPTrackerAnnounceQuery(t *testing.T) {
	tests := []struct {
		name   string
		suffix string // aggiunto all'announce URL
		mutate func(r *TrackerRequest)
		want   map[string]string
		absent []string
	}{
		{
			name: "all params",
			want: map[string]string{
				"port": "6881", "uploaded": "10", "downloaded": "20", "left": "30",
				"compact": "1", "event": "started", "numwant": "50",
			},
		},
		{name: "event completed", mutate: func(r *TrackerRequest) { r.Event = EventCompleted }, want: map[string]string{"event": "completed"}},
		{name: "event stopped", mutate: func(r *TrackerRequest) { r.Event = EventStopped }, want: map[string]string{"event": "stopped"}},
		{name: "no event when none", mutate: func(r *TrackerRequest) { r.Event = EventNone }, absent: []string{"event"}},
		{name: "no numwant when zero", mutate: func(r *TrackerRequest) { r.NumWant = 0 }, absent: []string{"numwant"}},
		{name: "keeps existing query", suffix: "?passkey=abc", want: map[string]string{"passkey": "abc", "port": "6881"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make(chan url.Values, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q, _ := url.ParseQuery(r.URL.RawQuery)
				got <- q
				w.Write(httpOKBody(compactV4))
			}))
			defer srv.Close()

			tr, err := NewHTTPTracker(srv.URL+"/announce"+tt.suffix, srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			req := validRequest()
			if tt.mutate != nil {
				tt.mutate(req)
			}

			if _, err := tr.Announce(context.Background(), req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			q := <-got
			// info_hash e peer_id sono binari: devono arrivare identici dopo l'unescape
			if q.Get("info_hash") != string(req.InfoHash[:]) {
				t.Errorf("info_hash = %x, want %x", q.Get("info_hash"), req.InfoHash)
			}
			if q.Get("peer_id") != string(req.Peer.PeerId[:]) {
				t.Errorf("peer_id = %x, want %x", q.Get("peer_id"), req.Peer.PeerId)
			}
			for k, v := range tt.want {
				if q.Get(k) != v {
					t.Errorf("param %s = %q, want %q", k, q.Get(k), v)
				}
			}
			for _, k := range tt.absent {
				if q.Has(k) {
					t.Errorf("param %s must be omitted, got %q", k, q.Get(k))
				}
			}
		})
	}
}

func TestHTTPTrackerAnnounceServerFailures(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		timeout time.Duration
	}{
		{
			name: "http 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "<html>boom</html>", http.StatusInternalServerError)
			},
			timeout: 5 * time.Second,
		},
		{
			name:    "200 with non bencode body",
			handler: func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>nope</html>")) },
			timeout: 5 * time.Second,
		},
		{
			name:    "context deadline while waiting",
			handler: func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			timeout: 100 * time.Millisecond,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			tr, err := NewHTTPTracker(srv.URL+"/announce", srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()

			if _, err := tr.Announce(ctx, validRequest()); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestDecodeHTTPResponse(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		wantErr       bool
		wantErrMsg    string
		wantInterval  time.Duration
		wantMinInt    time.Duration
		wantSeeders   int
		wantLeechers  int
		wantTrackerID string
		wantPeers     []string
	}{
		// --- casi validi ---
		{
			name: "stats and tracker id",
			body: "d8:completei10e10:incompletei5e8:intervali1800e12:min intervali900e" +
				"5:peers6:" + string(compactV4) + "10:tracker id3:abce",
			wantInterval: 1800 * time.Second, wantMinInt: 900 * time.Second,
			wantSeeders: 10, wantLeechers: 5, wantTrackerID: "abc",
			wantPeers: []string{"127.0.0.1:6881"},
		},
		{
			name:         "ipv4 and ipv6 peers",
			body:         "d8:intervali60e5:peers6:" + string(compactV4) + "6:peers618:" + string(compactV6) + "e",
			wantInterval: 60 * time.Second,
			wantPeers:    []string{"127.0.0.1:6881", "[::1]:80"},
		},
		{name: "empty compact peers", body: "d8:intervali60e5:peers0:e", wantInterval: 60 * time.Second},
		{
			name:         "dictionary model peers",
			body:         "d8:intervali60e5:peersld2:ip9:127.0.0.14:porti6881eeee",
			wantInterval: 60 * time.Second,
			wantPeers:    []string{"127.0.0.1:6881"},
		},
		{name: "failure reason", body: "d14:failure reason9:not founde", wantErr: true, wantErrMsg: "not found"},
		{name: "malformed compact length", body: "d8:intervali60e5:peers5:abcdee", wantErr: true},
		{name: "not bencode", body: "<html>nope</html>", wantErr: true},
		{name: "empty body", body: "", wantErr: true},
		{name: "both peer lists empty", body: "d8:intervali60e5:peers0:6:peers60:e", wantInterval: 60 * time.Second},
		{name: "no peer keys", body: "d8:intervali60ee", wantInterval: 60 * time.Second},
		{name: "only peers6", body: "d8:intervali60e6:peers618:" + string(compactV6) + "e", wantInterval: 60 * time.Second, wantPeers: []string{"[::1]:80"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := decodeHTTPResponse([]byte(tt.body))

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.wantErrMsg != "" {
					var te *TrackerError
					if !errors.As(err, &te) || !strings.Contains(te.Msg, tt.wantErrMsg) {
						t.Fatalf("err = %v, want *TrackerError containing %q", err, tt.wantErrMsg)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp.Interval != tt.wantInterval || resp.MinInterval != tt.wantMinInt {
				t.Errorf("intervals = %v / %v, want %v / %v", resp.Interval, resp.MinInterval, tt.wantInterval, tt.wantMinInt)
			}
			if resp.Seeders != tt.wantSeeders || resp.Leechers != tt.wantLeechers {
				t.Errorf("seeders/leechers = %d/%d, want %d/%d", resp.Seeders, resp.Leechers, tt.wantSeeders, tt.wantLeechers)
			}
			if resp.TrackerID != tt.wantTrackerID {
				t.Errorf("tracker id = %q, want %q", resp.TrackerID, tt.wantTrackerID)
			}
			if got := peerStrings(resp.Peers); !slices.Equal(got, tt.wantPeers) {
				t.Errorf("peers = %q, want %q", got, tt.wantPeers)
			}
		})
	}
}

func TestEscapeQueryString(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{name: "unreserved untouched", in: []byte("abc-._~"), want: "abc-._~"},
		{name: "binary and space", in: []byte{0x00, 0xFF, ' ', 'a'}, want: "%00%FF%20a"},
		{name: "reserved characters", in: []byte("a+b&c=d"), want: "a%2Bb%26c%3Dd"},
		{name: "empty", in: nil, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := escapeQueryString(tt.in); got != tt.want {
				t.Fatalf("escapeQueryString(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestConvertRequestEventToHTTP(t *testing.T) {
	tests := []struct {
		event TrackerEvent
		want  string
	}{
		{event: EventNone, want: ""},
		{event: EventCompleted, want: "completed"},
		{event: EventStarted, want: "started"},
		{event: EventStopped, want: "stopped"},
		{event: TrackerEvent(99), want: ""},
	}

	for _, tt := range tests {
		if got := convertRequestEventToHTTP(tt.event); got != tt.want {
			t.Errorf("convertRequestEventToHTTP(%d) = %q, want %q", tt.event, got, tt.want)
		}
	}
}
