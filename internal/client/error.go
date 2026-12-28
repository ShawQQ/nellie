package client

import "fmt"

type ClientError struct {
	Msg string
}

func (e *ClientError) Error() string {
	return fmt.Sprintf("client error: %s", e.Msg)
}

var (
	ErrClientClosed           = &ClientError{Msg: "client is already closed"}
	ErrClientDuplicateTorrent = &ClientError{Msg: "client already has torrent"}
)

type TorrentError struct {
	Msg string
}

func (e *TorrentError) Error() string {
	return fmt.Sprintf("Torrent error: %s", e.Msg)
}
