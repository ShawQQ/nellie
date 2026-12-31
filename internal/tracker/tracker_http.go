package tracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/net/ip"
	"github.com/ShawQQ/nellie/internal/peer"
)

const (
	defaultTimeout = 15 * time.Second
	maxReponseSize = 16 << 20
	userAgent      = "nellie-torrent"
)

type HTTPTracker struct {
	AnnounceURL *url.URL
	Client      *http.Client
}

// tipo di supporto per la decodifica della risposta GET
type httpAnnounceResponse struct {
	FailureReason bencode.BencodeString `bencode:"failure reason"` //malattia rara
	Interval      bencode.BencodeInt    `bencode:"interval"`
	MinInterval   bencode.BencodeInt    `bencode:"min interval"`
	TrackerID     bencode.BencodeString `bencode:"tracker id"`
	Complete      bencode.BencodeInt    `bencode:"complete"`   //seeders
	Incomplete    bencode.BencodeInt    `bencode:"incomplete"` //leechers
	Peers         bencode.BencodeValue  `bencode:"peers"`      //può essere una stringa (compacted peers) o un dizionario bencode
	Peers6        bencode.BencodeValue  `bencode:"peers6"`
}

func NewHTTPTracker(announce string, client *http.Client) (Tracker, error) {
	u, err := validHTTPAnnounce(announce)
	if err != nil {
		return nil, err
	}
	return &HTTPTracker{AnnounceURL: u, Client: client}, nil
}

func NewHTTPTrackerFromURL(announce string) (Tracker, error) {
	client := http.Client{Timeout: defaultTimeout}
	return NewHTTPTracker(announce, &client)
}

func (t *HTTPTracker) Announce(ctx context.Context, req *TrackerRequest) (*AnnounceResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("nil request")
	}
	err := t.announceURL(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, t.AnnounceURL.String(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("User-Agent", userAgent)
	resp, err := t.Client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReponseSize))
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("can't read tracker response, got: %s", err)}
	}
	response, err := decodeHTTPResponse(body)
	if err != nil {
		return nil, err
	}
	return response, nil
}

func validHTTPAnnounce(announce string) (*url.URL, error) {
	u, err := url.Parse(announce)
	if err != nil {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url: %s", announce)}
	}
	validScheme := []string{"http", "https"}
	if !slices.Contains(validScheme, u.Scheme) {
		return nil, &TrackerError{Msg: fmt.Sprintf("invalid announce url for HTTP tracker, found: %s", announce)}
	}
	return u, nil
}

// ritorna TrackerRequest come stringa GET
func (t *HTTPTracker) announceURL(req *TrackerRequest) error {
	err := req.Validate()
	if err != nil {
		return err
	}
	params := []string{
		"info_hash=" + escapeQueryString(req.InfoHash[:]),
		"peer_id=" + escapeQueryString(req.Peer.PeerId[:]),
		"port=" + url.QueryEscape(strconv.FormatUint(uint64(req.Peer.Port), 10)),
		"uploaded=" + url.QueryEscape(strconv.FormatUint(req.Uploaded, 10)),
		"downloaded=" + url.QueryEscape(strconv.FormatUint(req.Downloaded, 10)),
		"left=" + url.QueryEscape(strconv.FormatUint(req.Left, 10)),
		"compact=1",
	}
	ev := convertRequestEventToHTTP(req.Event)
	if ev != "" {
		params = append(params, "event="+ev)
	}
	if req.NumWant > 0 {
		params = append(params, "numwant="+strconv.FormatInt(int64(req.NumWant), 10))
	}
	query := strings.Join(params, "&")
	if t.AnnounceURL.RawQuery != "" {
		query = query + "&" + t.AnnounceURL.RawQuery
	}
	t.AnnounceURL.RawQuery = query
	return nil
}

func convertRequestEventToHTTP(e TrackerEvent) string {
	switch e {
	case EventCompleted:
		return "completed"
	case EventStarted:
		return "started"
	case EventStopped:
		return "stopped"
	default:
		return ""
	}
}

func decodeHTTPResponse(body []byte) (*AnnounceResponse, error) {
	raw := &httpAnnounceResponse{}
	err := bencode.UnmarshalTo(body, &raw)
	if err != nil {
		return nil, err
	}
	if raw.FailureReason != "" { //qualcuno ha risposto 200 OK con un errore dentro
		return nil, &TrackerError{Msg: string(raw.FailureReason)}
	}
	errs := make([]error, 0)
	peers := make([]peer.Peer, 0)
	if raw.Peers != nil {
		peer4, err := peer.DecodePeers(raw.Peers, ip.IPv4)
		peers = append(peers, peer4...)
		errs = append(errs, err)
	}
	if raw.Peers6 != nil {
		peer6, err := peer.DecodePeers(raw.Peers6, ip.IPv6)
		peers = append(peers, peer6...)
		errs = append(errs, err)
	}
	err = errors.Join(errs...)
	if len(peers) == 0 && err != nil {
		return nil, errors.Join(errs...)
	}
	return &AnnounceResponse{
		Interval:    time.Duration(raw.Interval) * time.Second,
		MinInterval: time.Duration(raw.MinInterval) * time.Second,
		Seeders:     int(raw.Complete),
		Leechers:    int(raw.Incomplete),
		TrackerID:   string(raw.TrackerID),
		Peers:       peers,
	}, nil
}

func escapeQueryString(b []byte) string {
	return strings.ReplaceAll(url.QueryEscape(string(b)), "+", "%20")
}
