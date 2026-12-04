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
	PieceLength bencode.BencodeInt    `bencode:"piece length"`
	Pieces      bencode.BencodeString `bencode:"pieces"`
	Name        bencode.BencodeString `bencode:"name"`
	MultiFile   bool
	FileLength  bencode.BencodeInt `bencode:"length"`
	Files       []TorrentInfoFiles `bencode:"files"`
	Private     bool               `bencode:"private"`
	MetaVersion int8               `bencoode:"meta version"`
}

type TorrentInfoFiles struct {
	Length bencode.BencodeInt      `bencode:"length"`
	Path   []bencode.BencodeString `bencode:"path"`
}

func ValidateTorrentMetadata(metadata *TorrentMetadata) error {
	if metadata.Info.Private && metadata.Announce == "" {
		return &MetadataError{Msg: "private mode set but no tracker found"}
	}
	return nil
}
