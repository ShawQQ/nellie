package disk

import "fmt"

//utilità per scrittura su disco
type DiskError struct {
	Msg string
}

func (e *DiskError) Error() string {
	return fmt.Sprintf("disk error: %s", e.Msg)
}

var ErrFileConflict = &DiskError{Msg: "existing file conflicts with torrent content"}
