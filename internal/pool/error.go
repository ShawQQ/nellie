package pool

import "fmt"

type PoolError struct {
	Msg string
}

func (e *PoolError) Error() string {
	return fmt.Sprintf("worker's pool error: %s", e.Msg)
}

var ErrNoPeer = &PoolError{Msg: "no peer available"}
var ErrBannedPeer = &PoolError{Msg: "worker is requesting from banned peer"}
