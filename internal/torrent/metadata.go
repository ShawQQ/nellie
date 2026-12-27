package torrent

import (
	"crypto/sha1"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/ShawQQ/nellie/internal/bencode"
)

type TorrentMetadata struct {
	Announce     string                                                          `bencode:"announce"`
	Info         TorrentInfo                                                     `bencode:"info"`
	AnnounceList bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]] `bencode:"announce-list"`
	Comment      bencode.BencodeString                                           `bencode:"comment"`
	CreatedBy    bencode.BencodeString                                           `bencode:"created by"`
	CreationDate bencode.BencodeInt                                              `bencode:"creation date"`
	Encoding     bencode.BencodeString                                           `bencode:"encoding"`
	UrlList      bencode.BencodeList[bencode.BencodeString]                      `bencode:"url-list"`
	HttpSeeds    bencode.BencodeList[bencode.BencodeString]                      `bencode:"httpseeds"`
	Nodes        bencode.BencodeList[bencode.BencodeString]                      `bencode:"nodes"`
	InfoHash     [sha1.Size]byte
	TotalSize    uint64
}

type TorrentInfo struct {
	PieceLength bencode.BencodeInt    `bencode:"piece length"`
	Pieces      bencode.BencodeString `bencode:"pieces"`
	Name        bencode.BencodeString `bencode:"name"`
	MultiFile   bool
	FileLength  bencode.BencodeInt    `bencode:"length"`
	Files       []TorrentInfoFiles    `bencode:"files"`
	Private     bool                  `bencode:"private"`
	MetaVersion uint8                 `bencode:"meta version"`
	PiecesASCII bencode.BencodeString //versione escaped di Pieces
}

type TorrentInfoFiles struct {
	Length bencode.BencodeInt      `bencode:"length"`
	Path   []bencode.BencodeString `bencode:"path"`
}

const (
	maxPieceLength = 16 << 20 //massimo 1mb per pezzo
)

func ValidateTorrentMetadata(metadata *TorrentMetadata) error {
	if metadata.Info.Private && !hasTracker(metadata) {
		return &MetadataError{Msg: "private mode set but no tracker found"}
	}
	total, err := validateInfo(&metadata.Info)
	if err != nil {
		slog.Error("Invalid metadata from torrent file", "metadata", metadata)
		return err
	}
	metadata.TotalSize = total
	return nil
}

func hasTracker(m *TorrentMetadata) bool {
	if m.Announce != "" {
		return true
	}
	for _, l := range m.AnnounceList {
		for _, url := range l {
			if url != "" {
				return true
			}
		}
	}
	return false
}

func validateInfo(info *TorrentInfo) (uint64, error) {
	err := validateMetaVersion(info)
	if err != nil {
		return 0, err
	}
	if !validName(info.Name) {
		return 0, &MetadataError{Msg: fmt.Sprintf("%s is not a valid path", info.Name)}
	}
	if info.PieceLength <= 0 || info.PieceLength > maxPieceLength {
		return 0, &MetadataError{Msg: fmt.Sprintf("piece length %d is not valid", info.PieceLength)}
	}
	if len(info.Pieces)%sha1.Size != 0 {
		return 0, &MetadataError{Msg: fmt.Sprintf("found %d piece, not a multiple of %d", len(info.Pieces), sha1.Size)}
	}
	total, err := validateContents(info)
	if err != nil {
		return 0, err
	}
	err = validatePiece(info, total)
	if err != nil {
		return 0, err
	}
	return total, nil
}

func validateMetaVersion(info *TorrentInfo) error {
	switch info.MetaVersion { //accetta solo v1 e ibridi, >=2 rifiutati
	case 0, 1: //ok, do nothing
		return nil
	case 2:
		if len(info.Pieces) == 0 { //non ibrido
			return &MetadataError{Msg: "v2 only not supported"}
		}
		return nil
	default:
		return &MetadataError{Msg: "unsupported torrent version"}
	}
}

func validateContents(info *TorrentInfo) (uint64, error) {
	if len(info.Files) == 0 {
		if info.FileLength < 0 {
			return 0, &MetadataError{Msg: fmt.Sprintf("invalid file length, found %d", info.FileLength)}
		}
		return uint64(info.FileLength), nil
	}
	var total uint64 = 0
	for i, f := range info.Files {
		pos := fmt.Sprintf("%d-th file", i)
		//validazione grandezza file
		if f.Length < 0 {
			return 0, &MetadataError{Msg: fmt.Sprintf("%s length is invalid, found %d", pos, f.Length)}
		}
		if uint64(f.Length) > math.MaxUint64-total {
			return 0, &MetadataError{Msg: fmt.Sprintf("%s total size overflow", pos)}
		}
		total += uint64(f.Length)
		//validazione nomi cartelle
		if len(f.Path) == 0 {
			return 0, &MetadataError{Msg: fmt.Sprintf("%s path is empty", pos)}
		}
		for _, part := range f.Path {
			if !validName(part) {
				return 0, &MetadataError{Msg: fmt.Sprintf("%s has invalid part name %s", pos, part)}
			}
		}
	}
	return total, nil
}

func validatePiece(info *TorrentInfo, total uint64) error {
	length := uint64(info.PieceLength)
	want := total / length
	if total%length != 0 {
		want++
	}
	got := uint64(len(info.Pieces) / sha1.Size)
	if got != want {
		return &MetadataError{Msg: fmt.Sprintf("got %d hashes, want %d for %d bytes with length %d", got, want, total, length)}
	}
	return nil
}

func validName(s bencode.BencodeString) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(string(s), "/\x00")
}
