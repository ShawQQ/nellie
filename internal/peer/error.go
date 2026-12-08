package peer

import "fmt"

type PeerError struct {
	Msg string
}

func (e *PeerError) Error() string {
	return fmt.Sprintf("Invalid peer: %s", e.Msg)
}

type MessageError struct {
	Msg string
}

func (e *MessageError) Error() string {
	return fmt.Sprintf("Invalid message: %s", e.Msg)
}
