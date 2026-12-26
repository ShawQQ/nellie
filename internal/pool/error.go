package pool

import "fmt"

type PoolError struct {
	Msg string
}

func (e *PoolError) Error() string {
	return fmt.Sprintf("worker's pool error: %s", e.Msg)
}
