// utilità per la scrittura/lettura da su disco
package disk

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/ShawQQ/nellie/internal/torrent"
)

type entry struct {
	path   string //relativo a root
	offset int64  //posizione nel contenuto del torrent
	length int64
}

type Files struct {
	root    *os.Root //impedisce di uscire dalla cartella di download, anche tramite symlink
	entries []entry
	total   int64
}

// Open crea in dir i file descritti da m, portandoli alla dimensione finale.
// I file già esistenti non vengono svuotati
func Open(dir string, m *torrent.TorrentMetadata) (*Files, error) {
	if m == nil {
		return nil, &DiskError{Msg: "metadata is nil"}
	}
	entries, total, err := layout(m)
	if err != nil {
		return nil, err
	}
	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f := &Files{root: root, entries: entries, total: total}
	//controlla che le entries siano scrivibili su disco senza corrompere file già presenti
	for _, e := range entries {
		err = f.check(e)
		if err != nil {
			root.Close()
			return nil, err
		}
	}
	for _, e := range entries {
		err = f.allocate(e)
		if err != nil {
			root.Close()
			return nil, err
		}
	}
	return f, nil
}

// verifica che il file, se già presente, possa essere usato senza perdere dati
func (f *Files) check(e entry) error {
	info, err := f.root.Stat(e.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (info.Size() != 0 && info.Size() != e.length) {
		return ErrFileConflict
	}
	return nil
}

func layout(m *torrent.TorrentMetadata) ([]entry, int64, error) {
	if m.TotalSize > math.MaxInt64 {
		slog.Error("Torrent size is too large", "metadata", m)
		return nil, 0, &DiskError{Msg: "wtf"}
	}
	name := string(m.Info.Name)
	if len(m.Info.Files) == 0 {
		length := int64(m.Info.FileLength)
		return []entry{{path: name, length: length}}, length, nil
	}
	entries := make([]entry, 0, len(m.Info.Files))
	seen := make(map[string]bool)
	offset := int64(0)
	for _, file := range m.Info.Files {
		parts := []string{name}
		for _, p := range file.Path {
			parts = append(parts, string(p))
		}
		path := filepath.Join(parts...)
		if seen[path] {
			return nil, 0, &DiskError{Msg: fmt.Sprintf("duplicated file %s", path)}
		}
		seen[path] = true
		entries = append(entries, entry{path: path, offset: offset, length: int64(file.Length)})
		offset += int64(file.Length)
	}
	return entries, offset, nil
}

func (f *Files) allocate(e entry) (err error) {
	err = f.root.MkdirAll(filepath.Dir(e.path), 0o755)
	if err != nil {
		return err
	}
	file, err := f.root.OpenFile(e.path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() == e.length {
		return nil
	}
	return file.Truncate(e.length)
}

func (f *Files) WriteAt(b []byte, off int64) (int, error) {
	if off < 0 || off > f.total || int64(len(b)) > f.total-off {
		return 0, &DiskError{Msg: fmt.Sprintf("write of %d bytes at %d out of bounds", len(b), off)}
	}
	return f.span(b, off, os.O_WRONLY, (*os.File).WriteAt)
}

func (f *Files) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, &DiskError{Msg: "negative offset"}
	}
	n, err := f.span(b, off, os.O_RDONLY, (*os.File).ReadAt)
	if err == nil && n < len(b) {
		err = io.EOF
	}
	return n, err
}

// applica op alle porzioni di b che ricadono nei diversi file
func (f *Files) span(b []byte, off int64, flag int, op func(*os.File, []byte, int64) (int, error)) (int, error) {
	first := sort.Search(len(f.entries), func(i int) bool {
		return f.entries[i].offset+f.entries[i].length > off
	})
	done := 0
	for _, e := range f.entries[first:] {
		if done == len(b) {
			break
		}
		if e.length == 0 {
			continue
		}
		local := off + int64(done) - e.offset
		size := int(min(int64(len(b)-done), e.length-local))
		file, err := f.root.OpenFile(e.path, flag, 0)
		if err != nil {
			return done, err
		}
		n, err := op(file, b[done:done+size], local)
		done += n
		err = errors.Join(err, file.Close())
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// Sync forza la scrittura su disco di tutti i file
func (f *Files) Sync() error {
	for _, e := range f.entries {
		file, err := f.root.OpenFile(e.path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		err = errors.Join(file.Sync(), file.Close())
		if err != nil {
			return err
		}
	}
	slog.Info("File saved", "file", f)
	return nil
}

func (f *Files) Close() error {
	return f.root.Close()
}
