package client

type TorrentState uint8

const (
	StateDownloading TorrentState = iota
	StateCompleted
	StateStopped
	StateFailed
)

func (s TorrentState) String() string {
	switch s {
	case StateDownloading:
		return "downloading"
	case StateCompleted:
		return "completed"
	case StateStopped:
		return "stopped"
	case StateFailed:
		return "failed"
	default:
		return "???"
	}
}
