package torrent

import (
	"crypto/sha1"
	"log/slog"
	"os"
	"strconv"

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
		slog.Error("Can't validate torrent file, invalid metadata", "error", err)
		return nil, err
	}
	result.Info.MultiFile = result.Info.Files != nil
	result.Info.PiecesASCII = bencode.BencodeString(strconv.QuoteToASCII(string(result.Info.Pieces)))
	result.InfoHash, err = infoHash(f)
	if err != nil {
		return nil, err
	}
	slog.Info("Parsed file with success", "file", result)
	return result, nil
}

func infoHash(data []byte) ([sha1.Size]byte, error) {
	v, err := bencode.Unmarshal(data)
	if err != nil {
		return [sha1.Size]byte{}, err
	}
	root, _ := v[0].(bencode.BencodeDictionary[bencode.BencodeValue])
	info, _ := root["info"]
	b, err := bencode.Marshal([]bencode.BencodeValue{info})
	if err != nil {
		return [sha1.Size]byte{}, err
	}
	return sha1.Sum(b), nil
}
