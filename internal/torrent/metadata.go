package torrent

import (
	"crypto/sha1"

	"github.com/ShawQQ/nellie/internal/bencode"
)

type TorrentMetadata struct {
	Announce bencode.BencodeString     `bencode:"announce"`
	Info     bencode.BencodeDictionary `bencode:"info"`
	InfoHash [sha1.Size]byte
}
