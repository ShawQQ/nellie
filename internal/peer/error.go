package peer

import "fmt"

type PeerError struct {
	Msg string
}

func (e *PeerError) Error() string {
	return fmt.Sprintf("Invalid peer: %s", e.Msg)
}
