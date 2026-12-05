package tracker

import "github.com/ShawQQ/nellie/internal/peer"

type TrackerRequest struct {
	InfoHash   uint
	Peer       peer.Peer
	Uploaded   uint64
	Downloaded uint64
	Left       uint64
	Compact    bool
}
