package tracker

import (
	"crypto/sha1"
	"fmt"

	"github.com/ShawQQ/nellie/internal/peer"
	"github.com/ShawQQ/nellie/internal/torrent"
)

type TrackerEvent uint8

const (
	EventNone TrackerEvent = iota
	EventCompleted
	EventStarted
	EventStopped
)

type TrackerRequest struct {
	InfoHash   [sha1.Size]byte
	Peer       peer.Peer
	Uploaded   uint64
	Downloaded uint64
	Left       uint64
	Compact    bool
	Event      TrackerEvent
	NumWant    int32
}

func NewTrackerRequest(m *torrent.TorrentMetadata, peer *peer.Peer) (*TrackerRequest, error) {
	if m == nil {
		return nil, fmt.Errorf("nil metadata")
	}
	if peer == nil {
		return nil, fmt.Errorf("nil peer")
	}
	err := torrent.ValidateTorrentMetadata(m)
	if err != nil {
		return nil, err
	}
	err = peer.Validate()
	if err != nil {
		return nil, err
	}
	req := &TrackerRequest{
		InfoHash: m.InfoHash,
		Peer:     *peer,
		Left:     m.TotalSize,
		Compact:  true,
		Event:    EventStarted,
	}
	err = req.Validate()
	if err != nil {
		return nil, err
	}
	return req, nil
}

func (r *TrackerRequest) Validate() error {
	if r.InfoHash == ([sha1.Size]byte{}) {
		return &TrackerRequestError{Msg: "found empty info hash"}
	}
	if r.NumWant < 0 {
		return &TrackerRequestError{Msg: fmt.Sprintf("invalid num want, found %d", r.NumWant)}
	}
	return nil
}
