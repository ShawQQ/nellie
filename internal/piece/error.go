package piece

import "fmt"

type PieceError struct {
	Msg string
}

func (e *PieceError) Error() string {
	return fmt.Sprintf("piece queue: %s", e.Msg)
}

var (
	ErrCompleted    = &PieceError{Msg: "all pieces completed"}
	ErrNotRequested = &PieceError{Msg: "block not requested from this peer"}
)

type PieceStorageError struct {
	Msg string
}

func (e *PieceStorageError) Error() string {
	return fmt.Sprintf("storage error: %s", e.Msg)
}

var ErrHashMismatch = &PieceStorageError{Msg: "piece hash mismatch"}
