package disk

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShawQQ/nellie/internal/bencode"
	"github.com/ShawQQ/nellie/internal/torrent"
)

func multiFile(lengths map[string]int, order ...string) *torrent.TorrentMetadata {
	m := &torrent.TorrentMetadata{Info: torrent.TorrentInfo{Name: "root"}}
	for _, name := range order {
		m.Info.Files = append(m.Info.Files, torrent.TorrentInfoFiles{
			Length: bencode.BencodeInt(lengths[name]),
			Path:   []bencode.BencodeString{"sub", bencode.BencodeString(name)},
		})
		m.TotalSize += uint64(lengths[name])
	}
	return m
}

func TestFilesAcrossBoundaries(t *testing.T) {
	dir := t.TempDir()
	lengths := map[string]int{"a": 3, "empty": 0, "b": 2, "c": 4}
	f, err := Open(dir, multiFile(lengths, "a", "empty", "b", "c"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("2345678"), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("01"), 0); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"a": "012", "empty": "", "b": "34", "c": "5678"} {
		got, err := os.ReadFile(filepath.Join(dir, "root", "sub", name))
		if err != nil || string(got) != want {
			t.Fatalf("file %s: got %q, err %v, want %q", name, got, err, want)
		}
	}
	buf := make([]byte, 6)
	n, err := f.ReadAt(buf, 4)
	if n != 5 || err != io.EOF || !bytes.Equal(buf[:n], []byte("45678")) {
		t.Fatalf("got %d %q %v", n, buf[:n], err)
	}
	if _, err := f.WriteAt([]byte("xx"), 8); err == nil {
		t.Fatal("expected out of bounds error")
	}
}

func TestOpenDuplicatedFile(t *testing.T) {
	_, err := Open(t.TempDir(), multiFile(map[string]int{"a": 1}, "a", "a"))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestOpenDoesNotFollowSymlinkOutside(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "root")); err != nil {
		t.Skip(err)
	}
	_, err := Open(dir, multiFile(map[string]int{"a": 1}, "a"))
	if err == nil {
		t.Fatal("expected error")
	}
}
