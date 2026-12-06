package tracker

import "fmt"

type TrackerError struct {
	Msg string
}

func (e *TrackerError) Error() string {
	return fmt.Sprintf("tracker failure: %s", e.Msg)
}

type TrackerRequestError struct {
	Msg string
}

func (e *TrackerRequestError) Error() string {
	return fmt.Sprintf("tracker request malformed: %s", e.Msg)
}
