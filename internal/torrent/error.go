package torrent

import "fmt"

type MetadataError struct {
	Msg string
}

func (e *MetadataError) Error() string {
	return fmt.Sprintf("Invalid torrent metadata: %s", e.Msg)
}
