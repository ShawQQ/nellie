package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

type AnnounceResponse struct {
	Interval    time.Duration //tempo prima di ripetere l'announce
	MinInterval time.Duration
	Seeders     int
	Leechers    int
	TrackerID   string
	Warning     string
	Peers       []peer.Peer
}

type Tracker interface {
	Announce(ctx context.Context, req *TrackerRequest) (*AnnounceResponse, error)
}

var trackerFactories = map[string]func(announce string) (Tracker, error){
	"http":  NewHTTPTrackerFromURL,
	"https": NewHTTPTrackerFromURL,
	"udp":   NewUDPTrackerFromURL,
}

func NewTracker(announce string) (Tracker, error) {
	u, err := url.Parse(announce)
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url: %s", announce)}
	}
	req, ok := trackerFactories[strings.ToLower(u.Scheme)]
	if !ok {
		return nil, &TrackerError{Msg: fmt.Sprintf("unsupported scheme for tracker: %s", u.Scheme)}
	}
	return req(announce)
}

func FetchPeers(ctx context.Context, m *torrent.TorrentMetadata, p *peer.Peer) (*AnnounceResponse, error) {
	req, err := NewTrackerRequest(m, p)
	if err != nil {
		return nil, err
	}
	urls := trackerURLs(m)
	if len(urls) == 0 {
		return nil, &TrackerError{Msg: "no tracker found"}
	}
	errs := make([]error, 0)
	for _, announce := range urls {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tracker, err := NewTracker(announce)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		resp, err := tracker.Announce(ctx, req)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		return resp, nil //prendi prima risposta buoona
	}
	return nil, errors.Join(errs...)
}

// ritorna gli url da provare seguendo la classificazione in tier.
// Se m contiene announce-list, il campo announce viene ignorato (BEP 12)
func trackerURLs(m *torrent.TorrentMetadata) []string {
	urls := make([]string, 0)
	for _, tier := range m.AnnounceList {
		for _, u := range tier {
			if u != "" {
				urls = append(urls, string(u))
			}
		}
	}
	if len(urls) == 0 {
		if m.Announce == "" {
			return nil
		}
		return []string{m.Announce}
	}
	return urls
}
