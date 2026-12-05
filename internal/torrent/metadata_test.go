package torrent

import (
	"crypto/sha1"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
)

// makePieces genera n hash SHA-1 fittizi (20 byte ciascuno).
func makePieces(n int) bencode.BencodeString {
	return bencode.BencodeString(strings.Repeat("x", n*sha1.Size))
}

// validSingleFile restituisce metadata validi per un torrent a file singolo:
// 32768 byte con pezzi da 16384 -> 2 hash.
func validSingleFile() *TorrentMetadata {
	return &TorrentMetadata{
		Announce: "http://tracker.example.com/announce",
		Info: TorrentInfo{
			PieceLength: 16384,
			Pieces:      makePieces(2),
			Name:        "file.bin",
			FileLength:  32768,
		},
	}
}

// validMultiFile restituisce metadata validi per un torrent multi file:
// 10 + 22 = 32 byte con pezzi da 16 -> 2 hash.
func validMultiFile() *TorrentMetadata {
	return &TorrentMetadata{
		Announce: "http://tracker.example.com/announce",
		Info: TorrentInfo{
			PieceLength: 16,
			Pieces:      makePieces(2),
			Name:        "folder",
			Files: []TorrentInfoFiles{
				{Length: 10, Path: []bencode.BencodeString{"a.txt"}},
				{Length: 22, Path: []bencode.BencodeString{"sub", "b.txt"}},
			},
		},
	}
}

func TestValidateTorrentMetadata(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(m *TorrentMetadata)
		base    func() *TorrentMetadata
		wantErr bool
	}{
		// --- casi validi ---
		{name: "valid single file", base: validSingleFile},
		{name: "valid multi file", base: validMultiFile},
		{
			name: "single file with zero length and no pieces",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.FileLength = 0
				m.Info.Pieces = ""
			},
		},
		{
			name: "piece length equal to max is accepted",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.PieceLength = maxPieceLength
				m.Info.FileLength = maxPieceLength
				m.Info.Pieces = makePieces(1)
			},
		},
		{
			name: "total not multiple of piece length rounds up",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.FileLength = 16385 // 2 pezzi
			},
		},

		// --- tracker / private ---
		{
			name: "private with announce",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Private = true
			},
		},
		{
			name: "private with only announce-list",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Private = true
				m.Announce = ""
				m.AnnounceList = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]{
					{"", ""},
					{"http://tracker.example.com/announce"},
				}
			},
		},
		{
			name: "private without any tracker",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Private = true
				m.Announce = ""
			},
			wantErr: true,
		},
		{
			name: "private with announce-list containing only empty urls",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Private = true
				m.Announce = ""
				m.AnnounceList = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]{
					{""},
					{},
				}
			},
			wantErr: true,
		},
		{
			name: "non private without tracker is accepted",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Announce = ""
			},
		},

		// --- nome ---
		{name: "empty name", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "" }, wantErr: true},
		{name: "name is dot", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "." }, wantErr: true},
		{name: "name is dot dot", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = ".." }, wantErr: true},
		{name: "name with slash", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "a/b" }, wantErr: true},
		{name: "name with path traversal", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "../etc" }, wantErr: true},
		{name: "name with null byte", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "a\x00b" }, wantErr: true},
		{name: "name with dots inside is ok", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Name = "..hidden.." }},

		// --- piece length ---
		{name: "piece length zero", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.PieceLength = 0 }, wantErr: true},
		{name: "piece length negative", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.PieceLength = -1 }, wantErr: true},
		{name: "piece length above max", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.PieceLength = maxPieceLength + 1 }, wantErr: true},

		// --- pieces ---
		{name: "pieces not multiple of 20", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Pieces += "x" }, wantErr: true},
		{name: "too few hashes", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Pieces = makePieces(1) }, wantErr: true},
		{name: "too many hashes", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Pieces = makePieces(3) }, wantErr: true},
		{name: "no hashes but non-empty content", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.Pieces = "" }, wantErr: true},

		// --- single file ---
		{name: "negative single file length", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.FileLength = -1 }, wantErr: true},

		// --- multi file ---
		{
			name: "multi file: negative length",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Files[0].Length = -1
			},
			wantErr: true,
		},
		{
			name: "multi file: empty path",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Files[1].Path = nil
			},
			wantErr: true,
		},
		{
			name: "multi file: invalid path part (..)",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Files[1].Path = []bencode.BencodeString{"..", "b.txt"}
			},
			wantErr: true,
		},
		{
			name: "multi file: invalid path part (slash)",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Files[0].Path = []bencode.BencodeString{"a/b.txt"}
			},
			wantErr: true,
		},
		{
			name: "multi file: empty path part",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Files[0].Path = []bencode.BencodeString{"sub", ""}
			},
			wantErr: true,
		},
		{
			name: "multi file: total size overflow",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				// 3 * MaxInt64 > MaxUint64
				m.Info.Files = []TorrentInfoFiles{
					{Length: bencode.BencodeInt(math.MaxInt64), Path: []bencode.BencodeString{"a"}},
					{Length: bencode.BencodeInt(math.MaxInt64), Path: []bencode.BencodeString{"b"}},
					{Length: bencode.BencodeInt(math.MaxInt64), Path: []bencode.BencodeString{"c"}},
				}
			},
			wantErr: true,
		},
		{
			name: "multi file: wrong number of hashes",
			base: validMultiFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.Pieces = makePieces(5)
			},
			wantErr: true,
		},

		// --- meta version ---
		{name: "meta version 0 (v1)", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.MetaVersion = 0 }},
		{name: "meta version 1", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.MetaVersion = 1 }},
		{name: "meta version 2 hybrid (has pieces)", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.MetaVersion = 2 }},
		{
			name: "meta version 2 v2-only (no pieces)",
			base: validSingleFile,
			mutate: func(m *TorrentMetadata) {
				m.Info.MetaVersion = 2
				m.Info.Pieces = ""
			},
			wantErr: true,
		},
		{name: "meta version 3 unsupported", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.MetaVersion = 3 }, wantErr: true},
		{name: "meta version 255 unsupported", base: validSingleFile, mutate: func(m *TorrentMetadata) { m.Info.MetaVersion = 255 }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.base()
			if tt.mutate != nil {
				tt.mutate(m)
			}

			err := ValidateTorrentMetadata(m)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				var me *MetadataError
				if !errors.As(err, &me) {
					t.Fatalf("expected *MetadataError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestHasTracker(t *testing.T) {
	type list = bencode.BencodeList[bencode.BencodeList[bencode.BencodeString]]

	tests := []struct {
		name     string
		announce string
		list     list
		want     bool
	}{
		{name: "nothing", want: false},
		{name: "announce only", announce: "http://t/a", want: true},
		{name: "announce-list only", list: list{{"http://t/a"}}, want: true},
		{name: "announce-list second tier", list: list{{""}, {"", "http://t/a"}}, want: true},
		{name: "announce-list only empty strings", list: list{{""}, {"", ""}}, want: false},
		{name: "announce-list with empty tiers", list: list{{}, {}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &TorrentMetadata{Announce: tt.announce, AnnounceList: tt.list}
			if got := hasTracker(m); got != tt.want {
				t.Fatalf("hasTracker() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidName(t *testing.T) {
	tests := []struct {
		in   bencode.BencodeString
		want bool
	}{
		{"file.txt", true},
		{"with space", true},
		{"..hidden", true},
		{"a.b", true},
		{"", false},
		{".", false},
		{"..", false},
		{"a/b", false},
		{"/abs", false},
		{"trailing/", false},
		{"nul\x00byte", false},
	}

	for _, tt := range tests {
		if got := validName(tt.in); got != tt.want {
			t.Errorf("validName(%q) = %v, want %v", string(tt.in), got, tt.want)
		}
	}
}

func TestValidatePiece(t *testing.T) {
	tests := []struct {
		name    string
		length  bencode.BencodeInt
		pieces  int
		total   uint64
		wantErr bool
	}{
		{name: "exact multiple", length: 10, pieces: 3, total: 30},
		{name: "remainder adds one piece", length: 10, pieces: 4, total: 31},
		{name: "empty content", length: 10, pieces: 0, total: 0},
		{name: "smaller than one piece", length: 10, pieces: 1, total: 1},
		{name: "one too few", length: 10, pieces: 2, total: 30, wantErr: true},
		{name: "one too many", length: 10, pieces: 4, total: 30, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &TorrentInfo{PieceLength: tt.length, Pieces: makePieces(tt.pieces)}
			err := validatePiece(info, tt.total)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validatePiece() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateContents(t *testing.T) {
	t.Run("single file returns its length", func(t *testing.T) {
		total, err := validateContents(&TorrentInfo{FileLength: 1234})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1234 {
			t.Fatalf("total = %d, want 1234", total)
		}
	})

	t.Run("multi file sums lengths", func(t *testing.T) {
		m := validMultiFile()
		total, err := validateContents(&m.Info)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 32 {
			t.Fatalf("total = %d, want 32", total)
		}
	})

	t.Run("two max-int64 files do not overflow", func(t *testing.T) {
		info := &TorrentInfo{Files: []TorrentInfoFiles{
			{Length: bencode.BencodeInt(math.MaxInt64), Path: []bencode.BencodeString{"a"}},
			{Length: bencode.BencodeInt(math.MaxInt64), Path: []bencode.BencodeString{"b"}},
		}}
		total, err := validateContents(info)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := uint64(math.MaxInt64) * 2; total != want {
			t.Fatalf("total = %d, want %d", total, want)
		}
	})
}

func TestValidateMetaVersion(t *testing.T) {
	tests := []struct {
		name    string
		version uint8
		pieces  bencode.BencodeString
		wantErr bool
	}{
		{name: "0", version: 0},
		{name: "1", version: 1},
		{name: "2 hybrid", version: 2, pieces: makePieces(1)},
		{name: "2 v2 only", version: 2, wantErr: true},
		{name: "3", version: 3, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMetaVersion(&TorrentInfo{MetaVersion: tt.version, Pieces: tt.pieces})
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateMetaVersion() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
