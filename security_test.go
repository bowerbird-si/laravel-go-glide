package glide_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
)

type countingFS struct {
	glide.Filesystem
	reads atomic.Int64
}

func (c *countingFS) FileExists(ctx context.Context, p string) (bool, error) {
	c.reads.Add(1)
	return c.Filesystem.FileExists(ctx, p)
}

func (c *countingFS) Read(ctx context.Context, p string, maxBytes int64) ([]byte, error) {
	c.reads.Add(1)
	return c.Filesystem.Read(ctx, p, maxBytes)
}

func TestSecuritySignatureVerifiedBeforeWork(t *testing.T) {
	src := &countingFS{Filesystem: glide.NewMemoryFilesystem()}
	cache := &countingFS{Filesystem: glide.NewMemoryFilesystem()}
	signer, err := glide.NewHMACSignature("secret-key")
	if err != nil {
		t.Fatalf("NewHMACSignature: %v", err)
	}

	srv, err := glide.NewServer(glide.ServerConfig{
		Source:           src,
		Cache:            cache,
		Signer:           signer,
		RequireSignature: true,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Missing signature -> 403 and zero filesystem calls.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/photo.png?w=100", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing sig status = %d, want 403", rec.Code)
	}
	if src.reads.Load() != 0 || cache.reads.Load() != 0 {
		t.Fatalf("filesystem touched before signature check: src=%d cache=%d", src.reads.Load(), cache.reads.Load())
	}

	// Invalid signature -> 403 and zero filesystem calls.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/photo.png?w=100&s=0000", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("invalid sig status = %d, want 403", rec.Code)
	}
	if src.reads.Load() != 0 || cache.reads.Load() != 0 {
		t.Fatalf("filesystem touched on invalid signature: src=%d cache=%d", src.reads.Load(), cache.reads.Load())
	}

	// Duplicate query keys (HPP) -> 400 and zero filesystem calls.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/photo.png?w=100&w=9999&s=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate query status = %d, want 400", rec.Code)
	}
	if src.reads.Load() != 0 || cache.reads.Load() != 0 {
		t.Fatalf("filesystem touched on HPP: src=%d cache=%d", src.reads.Load(), cache.reads.Load())
	}
}

func TestSecurityPathTraversalAndSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	sourceDir := filepath.Join(tmp, "source")
	cacheDir := filepath.Join(tmp, "cache")
	wmDir := filepath.Join(tmp, "watermarks")
	secretFile := filepath.Join(tmp, "secret.png")

	for _, d := range []string{sourceDir, cacheDir, wmDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	pngBytes := makeSyntheticPNG(t, 20, 20)
	if err := os.WriteFile(secretFile, pngBytes, 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "ok.png"), pngBytes, 0o600); err != nil {
		t.Fatalf("write ok.png: %v", err)
	}
	// Symlink inside source pointing outside source root.
	if err := os.Symlink(secretFile, filepath.Join(sourceDir, "escape.png")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	srcFS, err := glide.NewLocalFilesystem(sourceDir)
	if err != nil {
		t.Fatalf("NewLocalFilesystem source: %v", err)
	}
	defer func() { _ = srcFS.Close() }()

	cacheFS, err := glide.NewLocalFilesystem(cacheDir)
	if err != nil {
		t.Fatalf("NewLocalFilesystem cache: %v", err)
	}
	defer func() { _ = cacheFS.Close() }()

	wmFS, err := glide.NewLocalFilesystem(wmDir)
	if err != nil {
		t.Fatalf("NewLocalFilesystem wm: %v", err)
	}
	defer func() { _ = wmFS.Close() }()

	srv, err := glide.NewServer(glide.ServerConfig{
		Source:     srcFS,
		Cache:      cacheFS,
		Watermarks: wmFS,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	badPaths := []string{
		"../secret.png",
		"%2e%2e%2fsecret.png",
		"sub/../../secret.png",
		"sub/%2e%2e/%2e%2e/secret.png",
		"file:///etc/passwd",
		"//example.test/secret.png",
		"a\\..\\secret.png",
		"C:/secret.png",
		"ok\x00.png",
	}
	for _, p := range badPaths {
		if _, err := srv.MakeImage(ctx, p, nil); !errors.Is(err, glide.ErrInvalidPath) {
			t.Errorf("MakeImage(%q) err = %v, want ErrInvalidPath", p, err)
		}
	}

	// Symlink escape must fail via os.Root confinement.
	if _, err := srv.MakeImage(ctx, "escape.png", nil); err == nil {
		t.Fatal("symlink escape should have failed")
	}

	// Watermark traversal must fail and never read outside watermarks disk.
	for _, mark := range []string{"../secret.png", "/etc/passwd", "sub/../../secret.png", "a\\b.png"} {
		if _, err := srv.MakeImage(ctx, "ok.png", glide.Params{"mark": mark}); !errors.Is(err, glide.ErrInvalidPath) {
			t.Errorf("watermark(%q) err = %v, want ErrInvalidPath", mark, err)
		}
	}
}

func TestSecurityPreDecodePixelBombCaps(t *testing.T) {
	ctx := context.Background()
	src := &countingFS{Filesystem: glide.NewMemoryFilesystem()}
	cache := glide.NewMemoryFilesystem()
	if err := src.Filesystem.Write(ctx, "ok.png", makeSyntheticPNG(t, 20, 20)); err != nil {
		t.Fatalf("write ok.png: %v", err)
	}

	limits := glide.DefaultLimits()
	limits.MaxDimension = 500
	limits.MaxPixels = 100_000
	limits.MaxDPR = 4.0
	limits.MaxCropZoom = 4.0
	limits.MaxWatermarkDimension = 200

	srv, err := glide.NewServer(glide.ServerConfig{
		Source: src,
		Cache:  cache,
		Limits: limits,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	bombParams := []glide.Params{
		{"w": "1000"},
		{"w": "400", "h": "400"},             // 160k > 100k pixels
		{"w": "200", "dpr": "4"},             // 800 > 500 dimension
		{"w": "100", "dpr": "5"},             // dpr > MaxDPR (4)
		{"w": "100", "fit": "crop-50-50-10"}, // zoom > MaxCropZoom (4)
		{"markw": "300"},                     // markw > MaxWatermarkDimension (200)
		{"border": "300,fff,expand"},         // 2*300 > 500
		{"w": "99999999999999999"},           // overflow
	}
	for _, p := range bombParams {
		if _, err := srv.MakeImage(ctx, "ok.png", p); !errors.Is(err, glide.ErrLimitExceeded) {
			t.Errorf("MakeImage(%v) err = %v, want ErrLimitExceeded", p, err)
		}
	}
	if src.reads.Load() != 0 {
		t.Fatalf("source was read %d times for pre-decode rejected params, want 0", src.reads.Load())
	}
}
