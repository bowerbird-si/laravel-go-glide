package glide

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var tempFileSeq atomic.Uint64

// FileMeta describes a stored file's size, MIME type, and last modification time.
type FileMeta struct {
	Size         int64
	MimeType     string
	LastModified time.Time
}

// Filesystem is the storage contract used by Server and Watermark for source,
// cache, and watermark disks, corresponding to PHP League\Flysystem\FilesystemOperator.
type Filesystem interface {
	// FileExists reports whether path exists as a regular file.
	FileExists(ctx context.Context, path string) (bool, error)
	// Read returns the bytes at path, enforcing maxBytes when maxBytes > 0.
	Read(ctx context.Context, path string, maxBytes int64) ([]byte, error)
	// Write atomically or directly writes data to path, creating parent directories as needed.
	Write(ctx context.Context, path string, data []byte) error
	// DeleteDirectory removes the directory at path and its contents.
	DeleteDirectory(ctx context.Context, path string) error
	// Stat returns metadata (size, MIME type, modification time) for path.
	Stat(ctx context.Context, path string) (FileMeta, error)
}

// ScopedFilesystem is optionally implemented by Filesystem types that can
// identify their underlying storage root/disk for automatic cache isolation
// when multiple servers share a cache filesystem.
type ScopedFilesystem interface {
	ScopeID() string
}

// DetectSafeRasterMIME inspects magic header bytes and returns a safe raster
// image MIME type (image/jpeg, image/png, image/gif, image/webp, or image/tiff).
// It never trusts filename extensions and rejects SVG, HTML, and unknown bytes.
func DetectSafeRasterMIME(head []byte) (string, bool) {
	switch {
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return "image/jpeg", true
	case len(head) >= 8 &&
		head[0] == 0x89 && head[1] == 'P' && head[2] == 'N' && head[3] == 'G' &&
		head[4] == 0x0D && head[5] == 0x0A && head[6] == 0x1A && head[7] == 0x0A:
		return "image/png", true
	case len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a"):
		return "image/gif", true
	case len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp", true
	case len(head) >= 4 && ((head[0] == 'I' && head[1] == 'I' && head[2] == 42 && head[3] == 0) ||
		(head[0] == 'M' && head[1] == 'M' && head[2] == 0 && head[3] == 42)):
		return "image/tiff", true
	default:
		return "", false
	}
}

// LocalFilesystem stores and reads files inside a single root directory using
// os.Root so symlinks and traversal attempts cannot escape the configured directory.
type LocalFilesystem struct {
	scopeID string
	root    *os.Root
}

// NewLocalFilesystem opens rootDir with os.OpenRoot for confined local storage.
func NewLocalFilesystem(rootDir string) (*LocalFilesystem, error) {
	if rootDir == "" {
		return nil, fmt.Errorf("%w: local filesystem root must not be empty", ErrInvalidConfig)
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve root %q: %v", ErrFilesystem, rootDir, err)
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: open root %q: %v", ErrFilesystem, absRoot, err)
	}
	return &LocalFilesystem{scopeID: "local:" + filepath.Clean(absRoot), root: root}, nil
}

// ScopeID identifies this local root directory for cache isolation.
func (l *LocalFilesystem) ScopeID() string { return l.scopeID }

// Close closes the underlying os.Root directory handle.
func (l *LocalFilesystem) Close() error {
	if l == nil || l.root == nil {
		return nil
	}
	return l.root.Close()
}

// FileExists reports whether the relative path exists as a regular file inside the root.
func (l *LocalFilesystem) FileExists(_ context.Context, p string) (bool, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return false, err
	}
	info, err := l.root.Stat(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("%w: stat %q: %v", ErrFilesystem, clean, err)
	}
	return info.Mode().IsRegular(), nil
}

// Read returns the contents of the regular file at p, rejecting files larger than maxBytes.
func (l *LocalFilesystem) Read(_ context.Context, p string, maxBytes int64) ([]byte, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return nil, err
	}
	f, err := l.root.Open(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrFileNotFound, clean)
		}
		return nil, fmt.Errorf("%w: open %q: %v", ErrFilesystem, clean, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("%w: stat %q: %v", ErrFilesystem, clean, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrFileNotFound, clean)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: file %q size %d exceeds max %d", ErrLimitExceeded, clean, info.Size(), maxBytes)
	}

	var r io.Reader = f
	if maxBytes > 0 {
		r = io.LimitReader(f, maxBytes+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%w: read %q: %v", ErrFilesystem, clean, err)
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: file %q exceeds max %d bytes", ErrLimitExceeded, clean, maxBytes)
	}
	return data, nil
}

// Write stores data at the relative path p inside the root, creating parent directories.
func (l *LocalFilesystem) Write(_ context.Context, p string, data []byte) error {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return err
	}
	dir := path.Dir(clean)
	if dir != "." && dir != "" {
		if err := l.mkdirAll(dir); err != nil {
			return fmt.Errorf("%w: mkdir %q: %v", ErrFilesystem, dir, err)
		}
	}

	tmpName := fmt.Sprintf("%s.tmp-%d-%d", clean, time.Now().UnixNano(), tempFileSeq.Add(1))
	f, err := l.root.OpenFile(tmpName, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("%w: create %q: %v", ErrFilesystem, clean, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = l.root.Remove(tmpName)
		if werr != nil {
			return fmt.Errorf("%w: write %q: %v", ErrFilesystem, clean, werr)
		}
		return fmt.Errorf("%w: close %q: %v", ErrFilesystem, clean, cerr)
	}
	if err := l.root.Rename(tmpName, clean); err != nil {
		_ = l.root.Remove(tmpName)
		return fmt.Errorf("%w: rename %q: %v", ErrFilesystem, clean, err)
	}
	return nil
}

func (l *LocalFilesystem) mkdirAll(dir string) error {
	parts := strings.Split(dir, "/")
	cur := ""
	for _, seg := range parts {
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if err := l.root.Mkdir(cur, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// DeleteDirectory deletes the directory at p and all files under it inside the root.
func (l *LocalFilesystem) DeleteDirectory(_ context.Context, p string) error {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return err
	}
	return l.removeAll(clean)
}

func (l *LocalFilesystem) removeAll(rel string) error {
	info, err := l.root.Lstat(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: lstat %q: %v", ErrFilesystem, rel, err)
	}
	if !info.IsDir() {
		if err := l.root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: remove %q: %v", ErrFilesystem, rel, err)
		}
		return nil
	}
	f, err := l.root.Open(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: open dir %q: %v", ErrFilesystem, rel, err)
	}
	entries, readErr := f.ReadDir(-1)
	_ = f.Close()
	if readErr != nil {
		return fmt.Errorf("%w: readdir %q: %v", ErrFilesystem, rel, readErr)
	}
	for _, e := range entries {
		child := rel + "/" + e.Name()
		if err := l.removeAll(child); err != nil {
			return err
		}
	}
	if err := l.root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: rmdir %q: %v", ErrFilesystem, rel, err)
	}
	return nil
}

// Stat returns size, magic-sniffed raster MIME type, and modification time for p.
func (l *LocalFilesystem) Stat(_ context.Context, p string) (FileMeta, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return FileMeta{}, err
	}
	f, err := l.root.Open(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return FileMeta{}, fmt.Errorf("%w: %s", ErrFileNotFound, clean)
		}
		return FileMeta{}, fmt.Errorf("%w: open %q: %v", ErrFilesystem, clean, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return FileMeta{}, fmt.Errorf("%w: stat %q: %v", ErrFilesystem, clean, err)
	}
	if !info.Mode().IsRegular() {
		return FileMeta{}, fmt.Errorf("%w: %s is not a regular file", ErrFileNotFound, clean)
	}
	var head [32]byte
	n, _ := io.ReadFull(f, head[:])
	mime, _ := DetectSafeRasterMIME(head[:n])
	return FileMeta{
		Size:         info.Size(),
		MimeType:     mime,
		LastModified: info.ModTime().UTC(),
	}, nil
}

// MemoryFilesystem is a concurrency-safe in-memory Filesystem implementation
// useful for tests, examples, and ephemeral caches.
type MemoryFilesystem struct {
	id    string
	mu    sync.RWMutex
	files map[string]memEntry
}

type memEntry struct {
	data    []byte
	modTime time.Time
}

// NewMemoryFilesystem creates an empty in-memory Filesystem with a
// collision-resistant random per-instance scope ID.
func NewMemoryFilesystem() *MemoryFilesystem {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("glide: crypto/rand unavailable: " + err.Error())
	}
	return &MemoryFilesystem{
		id:    hex.EncodeToString(raw[:]),
		files: make(map[string]memEntry),
	}
}

// ScopeID identifies this in-memory store instance for cache isolation.
func (m *MemoryFilesystem) ScopeID() string {
	return "mem:" + m.id
}

// FileExists reports whether p exists in the memory store.
func (m *MemoryFilesystem) FileExists(_ context.Context, p string) (bool, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return false, err
	}
	m.mu.RLock()
	_, ok := m.files[clean]
	m.mu.RUnlock()
	return ok, nil
}

// Read returns a copy of the stored bytes at p, enforcing maxBytes when positive.
func (m *MemoryFilesystem) Read(_ context.Context, p string, maxBytes int64) ([]byte, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	entry, ok := m.files[clean]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, clean)
	}
	if maxBytes > 0 && int64(len(entry.data)) > maxBytes {
		return nil, fmt.Errorf("%w: file %q size %d exceeds max %d", ErrLimitExceeded, clean, len(entry.data), maxBytes)
	}
	out := make([]byte, len(entry.data))
	copy(out, entry.data)
	return out, nil
}

// Write stores a copy of data at p.
func (m *MemoryFilesystem) Write(_ context.Context, p string, data []byte) error {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return err
	}
	buf := make([]byte, len(data))
	copy(buf, data)
	m.mu.Lock()
	m.files[clean] = memEntry{data: buf, modTime: time.Now().UTC()}
	m.mu.Unlock()
	return nil
}

// DeleteDirectory removes all stored entries at or under directory p.
func (m *MemoryFilesystem) DeleteDirectory(_ context.Context, p string) error {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return err
	}
	prefix := clean + "/"
	m.mu.Lock()
	for k := range m.files {
		if k == clean || strings.HasPrefix(k, prefix) {
			delete(m.files, k)
		}
	}
	m.mu.Unlock()
	return nil
}

// Stat returns size, magic-sniffed raster MIME type, and modification time for p.
func (m *MemoryFilesystem) Stat(_ context.Context, p string) (FileMeta, error) {
	clean, err := CleanRelativePath(p)
	if err != nil {
		return FileMeta{}, err
	}
	m.mu.RLock()
	entry, ok := m.files[clean]
	m.mu.RUnlock()
	if !ok {
		return FileMeta{}, fmt.Errorf("%w: %s", ErrFileNotFound, clean)
	}
	head := entry.data
	if len(head) > 32 {
		head = head[:32]
	}
	mime, _ := DetectSafeRasterMIME(head)
	return FileMeta{
		Size:         int64(len(entry.data)),
		MimeType:     mime,
		LastModified: entry.modTime,
	}, nil
}
