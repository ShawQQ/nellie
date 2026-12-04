package torrent

import (
	"os"

	"github.com/ShawQQ/nellie/internal/bencode"
)

func ParseFile(path string) (*TorrentMetadata, error) {
	f, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	result := &TorrentMetadata{}
	err = bencode.UnmarshalTo(f, result)
	if err != nil {
		return nil, err
	}
	err = ValidateTorrentMetadata(result)
	if err != nil {
		return nil, err
	}
	result.Info.MultiFile = result.Info.Files != nil
	return result, nil
}
