package glide_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-glide"
)

func TestServerCachePathsPHPParity(t *testing.T) {
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	srv, err := glide.NewServer(glide.ServerConfig{Source: src, Cache: cache})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Exact xxh3 cache path vectors from league/glide 4.2.1 ServerTest.php.
	got, err := srv.CachePath("image.jpg", glide.Params{"w": "100"})
	if err != nil {
		t.Fatalf("CachePath: %v", err)
	}
	if got != "image.jpg/382a458ecb704818" {
		t.Fatalf("CachePath(w=100) = %q, want %q", got, "image.jpg/382a458ecb704818")
	}

	got, err = srv.CachePath("image.jpg", nil)
	if err != nil {
		t.Fatalf("CachePath(empty): %v", err)
	}
	if got != "image.jpg/a2c14b0b5cf0e5a5" {
		t.Fatalf("CachePath(empty) = %q, want %q", got, "image.jpg/a2c14b0b5cf0e5a5")
	}

	// No folder grouping.
	srvFlat, err := glide.NewServer(glide.ServerConfig{
		Source:              src,
		Cache:               cache,
		GroupCacheInFolders: glide.Bool(false),
	})
	if err != nil {
		t.Fatalf("NewServer flat: %v", err)
	}
	got, err = srvFlat.CachePath("image.jpg", glide.Params{"w": "100"})
	if err != nil || got != "382a458ecb704818" {
		t.Fatalf("flat CachePath = %q, err=%v, want 382a458ecb704818", got, err)
	}

	// With file extensions, presets, defaults, and pjpg -> jpg mapping.
	srvExt, err := glide.NewServer(glide.ServerConfig{
		Source:                  src,
		Cache:                   cache,
		CacheWithFileExtensions: true,
		Presets: map[string]glide.Params{
			"gif":  {"fm": "gif"},
			"pjpg": {"fm": "pjpg"},
		},
	})
	if err != nil {
		t.Fatalf("NewServer ext: %v", err)
	}
	if got, err := srvExt.CachePath("image.jpg", glide.Params{"p": "gif"}); err != nil || got != "image.jpg/1521d6d426c257b2.gif" {
		t.Fatalf("preset gif = %q, err=%v", got, err)
	}
	if got, err := srvExt.CachePath("image.jpg", glide.Params{"p": "pjpg"}); err != nil || got != "image.jpg/58b79a7735b61b0d.jpg" {
		t.Fatalf("preset pjpg = %q, err=%v", got, err)
	}
}

func TestServerHTTPHeadersAndCaching(t *testing.T) {
	ctx := context.Background()
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()
	if err := src.Write(ctx, "cat.png", makeSyntheticPNG(t, 40, 20)); err != nil {
		t.Fatalf("write source: %v", err)
	}

	signer, err := glide.NewHMACSignature("test-secret-key-at-least-32-bytes")
	if err != nil {
		t.Fatalf("NewHMACSignature: %v", err)
	}

	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	srv, err := glide.NewServer(glide.ServerConfig{
		Source:           src,
		Cache:            cache,
		BaseURL:          "img",
		Signer:           signer,
		RequireSignature: true,
		Defaults:         glide.Params{"fm": "png"},
		Presets: map[string]glide.Params{
			"thumb": {"w": "20"},
		},
		Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	urls := glide.NewURLBuilder("/img", signer)
	signedURL, err := urls.GetURL("cat.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("GetURL: %v", err)
	}

	// First GET should generate, cache, and return 200 with full headers.
	req := httptest.NewRequest(http.MethodGet, signedURL, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "max-age=31536000, public" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Expires"); got != "Wed, 15 Dec 2027 12:00:00 GMT" {
		t.Errorf("Expires = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}

	// Conditional GET with matching ETag returns 304 Not Modified.
	req304 := httptest.NewRequest(http.MethodGet, signedURL, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", rec304.Code)
	}

	// Data URI helper.
	dataURI, err := srv.ImageAsBase64(ctx, "img/cat.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("ImageAsBase64: %v", err)
	}
	if !strings.HasPrefix(dataURI, "data:image/png;base64,") {
		t.Fatalf("unexpected data URI prefix: %q", dataURI[:min(30, len(dataURI))])
	}

	// DeleteCache removes cached folder.
	if err := srv.DeleteCache(ctx, "img/cat.png"); err != nil {
		t.Fatalf("DeleteCache: %v", err)
	}
	exists, err := srv.CacheFileExists(ctx, "img/cat.png", glide.Params{"p": "thumb"})
	if err != nil || exists {
		t.Fatalf("CacheFileExists after DeleteCache = (%v, %v), want (false, nil)", exists, err)
	}
}
