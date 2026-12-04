package torrent

import (
	"crypto/sha1"

	"github.com/ShawQQ/nellie/internal/bencode"
)

type TorrentMetadata struct {
	Announce     bencode.BencodeString `bencode:"announce"`
	Info         TorrentInfo           `bencode:"info"`
	AnnounceList bencode.BencodeList   `bencode:"announce-list"`
	Comment      bencode.BencodeString `bencode:"comment"`
	CreatedBy    bencode.BencodeString `bencode:"created by"`
	CreationDate bencode.BencodeInt    `bencode:"creation date"`
	Encoding     bencode.BencodeString `bencode:"encoding"`
	UrlList      bencode.BencodeList   `bencode:"url-list"`
	HttpSeeds    bencode.BencodeList   `bencode:"httpseeds"`
	Nodes        bencode.BencodeList   `bencode:"nodes"`
	InfoHash     [sha1.Size]byte
}

type TorrentInfo struct {
	PieceLength bencode.BencodeInt
	Pieces      bencode.BencodeString
	Name        bencode.BencodeString
	MultiFile   bool
	FileLength  bencode.BencodeInt
	Files       []TorrentInfoFiles
	Private     bool
	MetaVersion int8
}

type TorrentInfoFiles struct {
	Length bencode.BencodeInt
	Path   []bencode.BencodeString
}

func ValidateTorrentMetadata(metadata *TorrentMetadata) error {
	if metadata.Info.Private && metadata.Announce == "" {
		return &MetadataError{Msg: "private mode set but no tracker found"}
	}
	return nil
}
