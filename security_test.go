package glide_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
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

// opaqueFS wraps MemoryFilesystem without exposing ScopedFilesystem.
type opaqueFS struct {
	inner *glide.MemoryFilesystem
}

func (o *opaqueFS) FileExists(ctx context.Context, p string) (bool, error) {
	return o.inner.FileExists(ctx, p)
}
func (o *opaqueFS) Read(ctx context.Context, p string, max int64) ([]byte, error) {
	return o.inner.Read(ctx, p, max)
}
func (o *opaqueFS) Write(ctx context.Context, p string, d []byte) error {
	return o.inner.Write(ctx, p, d)
}
func (o *opaqueFS) DeleteDirectory(ctx context.Context, p string) error {
	return o.inner.DeleteDirectory(ctx, p)
}
func (o *opaqueFS) Stat(ctx context.Context, p string) (glide.FileMeta, error) {
	return o.inner.Stat(ctx, p)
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
		CacheNamespace:   "sig-test",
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

	// Malformed query string -> 400 and zero filesystem calls.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/photo.png?w=%zz&s=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed query status = %d, want 400", rec.Code)
	}
	if src.reads.Load() != 0 || cache.reads.Load() != 0 {
		t.Fatalf("filesystem touched on bad query: src=%d cache=%d", src.reads.Load(), cache.reads.Load())
	}
}

func TestSecuritySharedCacheIsolation(t *testing.T) {
	ctx := context.Background()
	sharedCache := glide.NewMemoryFilesystem()

	// Two distinct sources with different images at the exact same relative path "logo.png".
	srcA := glide.NewMemoryFilesystem()
	srcB := glide.NewMemoryFilesystem()

	redImg, _ := image.Create(16, 16)
	redImg.Fill(image.ColorRGB(230, 10, 10))
	redPNG, _ := redImg.ToPNG()

	blueImg, _ := image.Create(16, 16)
	blueImg.Fill(image.ColorRGB(10, 10, 230))
	bluePNG, _ := blueImg.ToPNG()

	if err := srcA.Write(ctx, "logo.png", redPNG.Bytes()); err != nil {
		t.Fatalf("write srcA: %v", err)
	}
	if err := srcB.Write(ctx, "logo.png", bluePNG.Bytes()); err != nil {
		t.Fatalf("write srcB: %v", err)
	}

	srvA, err := glide.NewServer(glide.ServerConfig{Source: srcA, Cache: sharedCache})
	if err != nil {
		t.Fatalf("NewServer A: %v", err)
	}
	srvB, err := glide.NewServer(glide.ServerConfig{Source: srcB, Cache: sharedCache})
	if err != nil {
		t.Fatalf("NewServer B: %v", err)
	}

	respA, err := srvA.ImageResponse(ctx, "logo.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("srvA.ImageResponse: %v", err)
	}
	respB, err := srvB.ImageResponse(ctx, "logo.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("srvB.ImageResponse: %v", err)
	}

	imgA, _ := image.Read(respA.Body)
	imgB, _ := image.Read(respB.Body)
	cA, _ := imgA.PickColor(4, 4)
	cB, _ := imgB.PickColor(4, 4)
	if cA.R < 200 || cB.B < 200 {
		t.Fatalf("shared cache leaked across sources: A=%+v B=%+v", cA, cB)
	}

	// Same source disk with different SourcePathPrefix must also isolate cache entries.
	tenantFS := glide.NewMemoryFilesystem()
	_ = tenantFS.Write(ctx, "tenant1/avatar.png", redPNG.Bytes())
	_ = tenantFS.Write(ctx, "tenant2/avatar.png", bluePNG.Bytes())
	t1, err := glide.NewServer(glide.ServerConfig{Source: tenantFS, SourcePathPrefix: "tenant1", Cache: sharedCache})
	if err != nil {
		t.Fatalf("NewServer t1: %v", err)
	}
	t2, err := glide.NewServer(glide.ServerConfig{Source: tenantFS, SourcePathPrefix: "tenant2", Cache: sharedCache})
	if err != nil {
		t.Fatalf("NewServer t2: %v", err)
	}
	r1, err := t1.ImageResponse(ctx, "avatar.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("t1: %v", err)
	}
	r2, err := t2.ImageResponse(ctx, "avatar.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("t2: %v", err)
	}
	i1, _ := image.Read(r1.Body)
	i2, _ := image.Read(r2.Body)
	p1, _ := i1.PickColor(4, 4)
	p2, _ := i2.PickColor(4, 4)
	if p1.R < 200 || p2.B < 200 {
		t.Fatalf("shared cache leaked across SourcePathPrefix: t1=%+v t2=%+v", p1, p2)
	}

	// Opaque filesystem without explicit CacheNamespace must fail closed.
	if _, err := glide.NewServer(glide.ServerConfig{
		Source: &opaqueFS{inner: srcA},
		Cache:  sharedCache,
	}); !errors.Is(err, glide.ErrInvalidConfig) {
		t.Fatalf("opaque source without CacheNamespace err = %v, want ErrInvalidConfig", err)
	}
}

func TestSecurityEscapedFilenamesRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	names := []string{
		"photo 100%.png",
		"photo #1.png",
		"sub/folder/2026 50% #2.png",
	}
	pngBytes := makeSyntheticPNG(t, 20, 20)
	for _, name := range names {
		if err := src.Write(ctx, name, pngBytes); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}

	signer, err := glide.NewSignature("roundtrip-secret-key-32-bytes!!")
	if err != nil {
		t.Fatalf("NewSignature: %v", err)
	}
	srv, err := glide.NewServer(glide.ServerConfig{
		Source:           src,
		Cache:            cache,
		BaseURL:          "img",
		Signer:           signer,
		RequireSignature: true,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	urls := glide.NewURLBuilder("/img", signer)

	for _, name := range names {
		signedURL, err := urls.GetURL(name, glide.Params{"w": "10", "fm": "png"})
		if err != nil {
			t.Fatalf("GetURL(%q): %v", name, err)
		}
		if strings.Contains(signedURL, "#") {
			t.Fatalf("GetURL(%q) leaked unescaped # fragment: %q", name, signedURL)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, signedURL, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("ServeHTTP(%q -> %q) status = %d, want 200", name, signedURL, rec.Code)
		}
	}

	// URLBuilder must reject traversal and encoded traversal/separators before signing.
	for _, bad := range []string{"../secret.png", "%2e%2e/secret.png", "a%2fb.png", "\\evil.test/x.png", "a?b=1.png"} {
		if _, err := urls.GetURL(bad, nil); !errors.Is(err, glide.ErrInvalidPath) {
			t.Errorf("GetURL(%q) err = %v, want ErrInvalidPath", bad, err)
		}
	}

	// Legacy MD5 mode must verify existing PHP Glide 4.2.1 URLs signed over escaped paths
	// (e.g. /img/photo%20example.png) while default HMAC-SHA256 strictly requires canonical decoded paths.
	if err := src.Write(ctx, "photo example.png", makeSyntheticPNG(t, 16, 16)); err != nil {
		t.Fatalf("write photo example.png: %v", err)
	}
	legacySig, err := glide.NewLegacyMD5Signature("secret")
	if err != nil {
		t.Fatalf("NewLegacyMD5Signature: %v", err)
	}
	srvLegacy, err := glide.NewServer(glide.ServerConfig{
		Source:           src,
		Cache:            glide.NewMemoryFilesystem(),
		BaseURL:          "/img",
		Signer:           legacySig,
		RequireSignature: true,
	})
	if err != nil {
		t.Fatalf("NewServer legacy: %v", err)
	}
	phpEscapedSig := legacySig.GenerateSignature("/img/photo%20example.png", glide.Params{"w": "10", "fm": "png"})
	legacyURL := "/img/photo%20example.png?fm=png&w=10&s=" + phpEscapedSig
	recLegacy := httptest.NewRecorder()
	srvLegacy.ServeHTTP(recLegacy, httptest.NewRequest(http.MethodGet, legacyURL, nil))
	if recLegacy.Code != http.StatusOK {
		t.Fatalf("legacy MD5 escaped-path URL status = %d, want 200", recLegacy.Code)
	}
	recLegacyBad := httptest.NewRecorder()
	srvLegacy.ServeHTTP(recLegacyBad, httptest.NewRequest(http.MethodGet, "/img/photo%20example.png?fm=png&w=10&s=00000000000000000000000000000000", nil))
	if recLegacyBad.Code != http.StatusForbidden {
		t.Fatalf("legacy MD5 tampered URL status = %d, want 403", recLegacyBad.Code)
	}

	// MemoryFilesystem instances must have distinct random 32-hex-char scope IDs.
	m1 := glide.NewMemoryFilesystem()
	m2 := glide.NewMemoryFilesystem()
	if m1.ScopeID() == m2.ScopeID() || len(m1.ScopeID()) != len("mem:")+32 {
		t.Fatalf("MemoryFilesystem ScopeIDs = %q, %q; want distinct 32-hex-char random IDs", m1.ScopeID(), m2.ScopeID())
	}
}

func TestSecurityRasterMIMESniffingIgnoresFakeExtension(t *testing.T) {
	ctx := context.Background()
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	// Upload a PNG named "photo.jpg" with CacheWithFileExtensions enabled.
	if err := src.Write(ctx, "photo.jpg", makeSyntheticPNG(t, 20, 20)); err != nil {
		t.Fatalf("write: %v", err)
	}
	srv, err := glide.NewServer(glide.ServerConfig{
		Source:                  src,
		Cache:                   cache,
		CacheWithFileExtensions: true,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	resp, err := srv.ImageResponse(ctx, "photo.jpg", nil)
	if err != nil {
		t.Fatalf("ImageResponse: %v", err)
	}
	if resp.ContentType != "image/png" {
		t.Fatalf("PNG uploaded as photo.jpg served as %q, want image/png", resp.ContentType)
	}

	// Poisoned SVG bytes in cache must fail closed with ErrUnsupportedFormat.
	cp, err := srv.CachePath("photo.jpg", nil)
	if err != nil {
		t.Fatalf("CachePath: %v", err)
	}
	if err := cache.Write(ctx, cp, []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); err != nil {
		t.Fatalf("poison cache: %v", err)
	}
	if _, err := srv.ImageResponse(ctx, "photo.jpg", nil); !errors.Is(err, glide.ErrUnsupportedFormat) {
		t.Fatalf("poisoned SVG cache err = %v, want ErrUnsupportedFormat", err)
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
		Source:         src,
		Cache:          cache,
		CacheNamespace: "bomb-test",
		Limits:         limits,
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
		{"w": "99999999999999999"},           // integer overflow
		{"w": "1e20"},                        // scientific notation overflow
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
