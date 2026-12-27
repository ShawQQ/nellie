package session

import "fmt"

type HandshakeStateError struct {
	State HandshakeState
	Msg   string
}

func (e *HandshakeStateError) Error() string {
	return fmt.Sprintf("handshake failed in state %s: %s", e.State, e.Msg)
}

//Genera l'errore a partire da una macchina m
func NewHandshakeStateError(m *HandshakeMachine, msg string) *HandshakeStateError {
	return &HandshakeStateError{State: m.State, Msg: msg}
}
