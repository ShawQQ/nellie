package torrent

import (
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

const testTracker = "http://tracker.example.com/announce"

// bencodeInfoSingle è un info dict a file singolo con chiavi in ordine
// alfabetico (quindi già in forma canonica): 10 byte, pezzi da 16384, 1 hash.
const (
	testPieces     = "01234567890123456789"
	bencodeSingle  = "d6:lengthi10e4:name8:test.bin12:piece lengthi16384e6:pieces20:" + testPieces + "e"
	bencodeMulti   = "d5:filesld6:lengthi10e4:pathl1:aeed6:lengthi10e4:pathl1:b1:ceee4:name6:folder12:piece lengthi16384e6:pieces20:" + testPieces + "e"
	bencodeBadName = "d6:lengthi10e4:name2:..12:piece lengthi16384e6:pieces20:" + testPieces + "e"
)

// wrapTorrent costruisce un .torrent a partire da un info dict già bencodato.
func wrapTorrent(info string) string {
	return fmt.Sprintf("d8:announce%d:%s4:info%se", len(testTracker), testTracker, info)
}

// writeTemp scrive content in un file temporaneo e ne restituisce il path.
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("cannot write temp file: %v", err)
	}
	return p
}

func TestParseFile_NonExistent(t *testing.T) {
	m, err := ParseFile(filepath.Join(t.TempDir(), "does-not-exist.torrent"))
	if err == nil {
		t.Fatal("expected an error for a missing file")
	}
	if m != nil {
		t.Errorf("expected nil metadata, got %+v", m)
	}
	if !os.IsNotExist(err) {
		t.Errorf("expected a not-exist error, got %v", err)
	}
}

func TestParseFile_NotBencode(t *testing.T) {
	path := writeTemp(t, "garbage.torrent", "this is definitely not bencode")

	m, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected an error for invalid bencode")
	}
	if m != nil {
		t.Errorf("expected nil metadata, got %+v", m)
	}
}

func TestParseFile_ValidationFails(t *testing.T) {
	path := writeTemp(t, "badname.torrent", wrapTorrent(bencodeBadName))

	m, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected a validation error for name \"..\"")
	}
	if m != nil {
		t.Errorf("expected nil metadata, got %+v", m)
	}
}

func TestParseFile_SingleFile(t *testing.T) {
	path := writeTemp(t, "single.torrent", wrapTorrent(bencodeSingle))

	m, err := ParseFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if m.Announce != testTracker {
		t.Errorf("Announce = %q, want %q", m.Announce, testTracker)
	}
	if m.Info.Name != "test.bin" {
		t.Errorf("Name = %q, want %q", m.Info.Name, "test.bin")
	}
	if m.Info.PieceLength != 16384 {
		t.Errorf("PieceLength = %d, want 16384", m.Info.PieceLength)
	}
	if m.Info.FileLength != 10 {
		t.Errorf("FileLength = %d, want 10", m.Info.FileLength)
	}
	if m.Info.MultiFile {
		t.Error("MultiFile = true, want false")
	}
	if len(m.Info.Files) != 0 {
		t.Errorf("Files = %v, want empty", m.Info.Files)
	}

	// ParseFile sostituisce Pieces con la versione quotata ASCII.
	if want := strconv.QuoteToASCII(testPieces); string(m.Info.PiecesASCII) != want {
		t.Errorf("Pieces = %q, want %q", m.Info.Pieces, want)
	}

	// L'info hash è lo SHA-1 dei byte dell'info dict originale.
	if want := sha1.Sum([]byte(bencodeSingle)); m.InfoHash != want {
		t.Errorf("InfoHash = %x, want %x", m.InfoHash, want)
	}
}

func TestParseFile_MultiFile(t *testing.T) {
	path := writeTemp(t, "multi.torrent", wrapTorrent(bencodeMulti))

	m, err := ParseFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !m.Info.MultiFile {
		t.Error("MultiFile = false, want true")
	}
	if m.Info.Name != "folder" {
		t.Errorf("Name = %q, want %q", m.Info.Name, "folder")
	}
	if len(m.Info.Files) != 2 {
		t.Fatalf("len(Files) = %d, want 2", len(m.Info.Files))
	}
	if f := m.Info.Files[0]; f.Length != 10 || len(f.Path) != 1 || f.Path[0] != "a" {
		t.Errorf("Files[0] = %+v, want length 10 path [a]", f)
	}
	if f := m.Info.Files[1]; f.Length != 10 || len(f.Path) != 2 || f.Path[0] != "b" || f.Path[1] != "c" {
		t.Errorf("Files[1] = %+v, want length 10 path [b c]", f)
	}

	if want := sha1.Sum([]byte(bencodeMulti)); m.InfoHash != want {
		t.Errorf("InfoHash = %x, want %x", m.InfoHash, want)
	}
}

func TestInfoHash(t *testing.T) {
	t.Run("matches sha1 of raw info dict", func(t *testing.T) {
		got, err := infoHash([]byte(wrapTorrent(bencodeSingle)))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := sha1.Sum([]byte(bencodeSingle)); got != want {
			t.Errorf("infoHash = %x, want %x", got, want)
		}
	})

	t.Run("invalid input returns error", func(t *testing.T) {
		if _, err := infoHash([]byte("not bencode")); err == nil {
			t.Error("expected an error for invalid bencode")
		}
	})
}
