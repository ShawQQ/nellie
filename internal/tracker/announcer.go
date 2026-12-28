package tracker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ShawQQ/nellie/internal/torrent"
)

type Announcer struct {
	Urls []string
}

func NewAnnouncer(m *torrent.TorrentMetadata) (*Announcer, error) {
	urls := trackerURLs(m)
	if len(urls) == 0 {
		slog.Error("No valid tracker found", "metadata", m)
		return nil, &TrackerError{Msg: fmt.Sprintf("torrent %s has no valid tracker", m.Info.Name)}
	}
	return &Announcer{Urls: trackerURLs(m)}, nil
}

func (a *Announcer) Announce(ctx context.Context, req *TrackerRequest) (*AnnounceResponse, error) {
	errs := make([]error, 0)
	for _, announce := range a.Urls {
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
