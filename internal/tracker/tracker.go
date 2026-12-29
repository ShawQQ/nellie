package tracker

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ShawQQ/nellie/internal/peer"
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
