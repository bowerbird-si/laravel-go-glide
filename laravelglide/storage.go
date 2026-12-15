package laravelglide

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/bowerbird-si/laravel-go-glide"
	"go.laravel.com/storage"
)

// StorageFilesystem adapts a Laravel for Go *storage.Disk to glide.Filesystem.
type StorageFilesystem struct {
	disk *storage.Disk
}

// NewStorageFilesystem wraps disk as a glide.Filesystem.
func NewStorageFilesystem(disk *storage.Disk) (*StorageFilesystem, error) {
	if disk == nil {
		return nil, fmt.Errorf("%w: storage disk must not be nil", glide.ErrInvalidConfig)
	}
	return &StorageFilesystem{disk: disk}, nil
}

// FileExists reports whether clean path p exists on the underlying storage disk.
func (s *StorageFilesystem) FileExists(ctx context.Context, p string) (bool, error) {
	clean, err := glide.CleanRelativePath(p)
	if err != nil {
		return false, err
	}
	ok, err := s.disk.Exists(ctx, clean)
	if err != nil {
		if errors.Is(err, fs.ErrInvalid) {
			return false, fmt.Errorf("%w: %v", glide.ErrInvalidPath, err)
		}
		return false, fmt.Errorf("%w: exists %q: %v", glide.ErrFilesystem, clean, err)
	}
	return ok, nil
}

// Read returns the bytes at p from the underlying storage disk, bounded by maxBytes.
func (s *StorageFilesystem) Read(ctx context.Context, p string, maxBytes int64) ([]byte, error) {
	clean, err := glide.CleanRelativePath(p)
	if err != nil {
		return nil, err
	}
	limit := maxBytes
	if limit <= 0 {
		limit = glide.DefaultMaxInputBytes
	}
	data, err := s.disk.GetWithLimit(ctx, clean, limit)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("%w: %s", glide.ErrFileNotFound, clean)
		case errors.Is(err, storage.ErrTooLarge):
			return nil, fmt.Errorf("%w: file %q exceeds max %d bytes", glide.ErrLimitExceeded, clean, limit)
		case errors.Is(err, fs.ErrInvalid):
			return nil, fmt.Errorf("%w: %v", glide.ErrInvalidPath, err)
		default:
			return nil, fmt.Errorf("%w: read %q: %v", glide.ErrFilesystem, clean, err)
		}
	}
	return data, nil
}

// Write stores data at p on the underlying storage disk.
func (s *StorageFilesystem) Write(ctx context.Context, p string, data []byte) error {
	clean, err := glide.CleanRelativePath(p)
	if err != nil {
		return err
	}
	if err := s.disk.Put(ctx, clean, data); err != nil {
		if errors.Is(err, fs.ErrInvalid) {
			return fmt.Errorf("%w: %v", glide.ErrInvalidPath, err)
		}
		return fmt.Errorf("%w: write %q: %v", glide.ErrFilesystem, clean, err)
	}
	return nil
}

// DeleteDirectory removes directory p and its contents on the underlying storage disk.
func (s *StorageFilesystem) DeleteDirectory(ctx context.Context, p string) error {
	clean, err := glide.CleanRelativePath(p)
	if err != nil {
		return err
	}
	if err := s.disk.DeleteDirectory(ctx, clean); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if errors.Is(err, fs.ErrInvalid) {
			return fmt.Errorf("%w: %v", glide.ErrInvalidPath, err)
		}
		return fmt.Errorf("%w: delete directory %q: %v", glide.ErrFilesystem, clean, err)
	}
	return nil
}

// Stat returns size, detected MIME type, and last modification time for p.
func (s *StorageFilesystem) Stat(ctx context.Context, p string) (glide.FileMeta, error) {
	clean, err := glide.CleanRelativePath(p)
	if err != nil {
		return glide.FileMeta{}, err
	}
	meta, err := s.disk.Stat(ctx, clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return glide.FileMeta{}, fmt.Errorf("%w: %s", glide.ErrFileNotFound, clean)
		}
		if errors.Is(err, fs.ErrInvalid) {
			return glide.FileMeta{}, fmt.Errorf("%w: %v", glide.ErrInvalidPath, err)
		}
		return glide.FileMeta{}, fmt.Errorf("%w: stat %q: %v", glide.ErrFilesystem, clean, err)
	}

	mime := meta.ContentType
	// Sniff magic bytes when extensionless cache files have no or generic ContentType.
	if mime == "" || !strings.HasPrefix(mime, "image/") {
		if f, err := s.disk.ReadStream(ctx, clean); err == nil {
			var head [512]byte
			n, _ := io.ReadFull(f, head[:])
			_ = f.Close()
			mime = sniffImageMime(head[:n], path.Ext(clean))
		}
	}
	if mime == "" {
		mime = "application/octet-stream"
	}

	return glide.FileMeta{
		Size:         meta.Size,
		MimeType:     mime,
		LastModified: meta.LastModified.UTC(),
	}, nil
}

func sniffImageMime(head []byte, ext string) string {
	if len(head) >= 12 && string(head[0:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(head) >= 4 && ((head[0] == 'I' && head[1] == 'I' && head[2] == 42 && head[3] == 0) ||
		(head[0] == 'M' && head[1] == 'M' && head[2] == 0 && head[3] == 42)) {
		return "image/tiff"
	}
	if len(head) > 0 {
		if detected := http.DetectContentType(head); strings.HasPrefix(detected, "image/") {
			return detected
		}
	}
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "jpg", "jpeg", "pjpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "tiff", "tif":
		return "image/tiff"
	default:
		return "application/octet-stream"
	}
}
