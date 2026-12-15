package glide_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
)

func TestServerCachePathsPHPParity(t *testing.T) {
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	srv, err := glide.NewServer(glide.ServerConfig{
		Source:            src,
		Cache:             cache,
		UnscopedCachePath: true,
	})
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
		UnscopedCachePath:   true,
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
		UnscopedCachePath:       true,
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
	// Non-raster source extension must not leak into cache suffix; falls back to .jpg.
	if got, err := srvExt.CachePath("upload.html", nil); err != nil || !strings.HasSuffix(got, ".jpg") {
		t.Fatalf("non-raster extension cache path = %q, err=%v, want .jpg suffix", got, err)
	}
}

func TestServerCacheHitSkipsSourceAndCustomCachePathFunc(t *testing.T) {
	ctx := context.Background()
	src := &countingFS{Filesystem: glide.NewMemoryFilesystem()}
	cache := glide.NewMemoryFilesystem()
	if err := src.Filesystem.Write(ctx, "cat.png", makeSyntheticPNG(t, 40, 20)); err != nil {
		t.Fatalf("write source: %v", err)
	}

	callbackCalls := 0
	srv, err := glide.NewServer(glide.ServerConfig{
		Source:          src,
		Cache:           cache,
		CachePathPrefix: "thumbs",
		CacheNamespace:  "tenant-a",
		CachePathFunc: func(_ *glide.Server, imagePath string, params glide.Params) (string, error) {
			callbackCalls++
			return imagePath + "/custom-" + params["w"], nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	cp1, err := srv.MakeImage(ctx, "cat.png", glide.Params{"w": "20", "fm": "png"})
	if err != nil {
		t.Fatalf("MakeImage 1: %v", err)
	}
	if callbackCalls == 0 || !strings.HasPrefix(cp1, "thumbs/tenant-a/") || !strings.HasSuffix(cp1, "/cat.png/custom-20") {
		t.Fatalf("custom cache path = %q (calls=%d)", cp1, callbackCalls)
	}
	readsAfterCold := src.reads.Load()
	if readsAfterCold == 0 {
		t.Fatal("expected cold render to read source")
	}

	// Second call must hit cache and perform ZERO source reads.
	cp2, err := srv.MakeImage(ctx, "cat.png", glide.Params{"w": "20", "fm": "png"})
	if err != nil || cp2 != cp1 {
		t.Fatalf("MakeImage 2 = (%q, %v), want %q", cp2, err, cp1)
	}
	if src.reads.Load() != readsAfterCold {
		t.Fatalf("cache hit still touched source: before=%d after=%d", readsAfterCold, src.reads.Load())
	}

	// DeleteCache must refuse to delete the namespace root when CachePathFunc returns a flat filename.
	srvRootAttempt, err := glide.NewServer(glide.ServerConfig{
		Source:          src,
		Cache:           cache,
		CachePathPrefix: "thumbs",
		CacheNamespace:  "tenant-a",
		CachePathFunc: func(_ *glide.Server, _ string, _ glide.Params) (string, error) {
			return "flatfile", nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer root attempt: %v", err)
	}
	if err := srvRootAttempt.DeleteCache(ctx, "cat.png"); !errors.Is(err, glide.ErrInvalidPath) {
		t.Fatalf("DeleteCache on namespace root err = %v, want ErrInvalidPath", err)
	}
}

func TestServerOutputLimitSeparateFromInputLimit(t *testing.T) {
	ctx := context.Background()
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	// Create a small synthetic JPEG (~600 bytes) that expands into a larger PNG (~1500+ bytes).
	canvas, _ := image.Create(48, 48)
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			canvas.DrawPixel(x, y, image.ColorRGB(uint8(x*5), uint8(y*5), uint8((x+y)*2)))
		}
	}
	jpgEnc, err := canvas.ToJPEG(40)
	if err != nil {
		t.Fatalf("ToJPEG: %v", err)
	}
	if err := src.Write(ctx, "small.jpg", jpgEnc.Bytes()); err != nil {
		t.Fatalf("write small.jpg: %v", err)
	}

	// MaxInputBytes tightly caps input (just above JPEG size), while MaxOutputBytes allows larger PNG.
	limits := glide.DefaultLimits()
	limits.MaxInputBytes = int64(len(jpgEnc.Bytes()) + 64)
	limits.MaxOutputBytes = 64 * 1024

	srv, err := glide.NewServer(glide.ServerConfig{
		Source: src,
		Cache:  cache,
		Limits: limits,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	resp, err := srv.ImageResponse(ctx, "small.jpg", glide.Params{"fm": "png"})
	if err != nil {
		t.Fatalf("ImageResponse failed with tight MaxInputBytes: %v", err)
	}
	if resp.ContentType != "image/png" || int64(len(resp.Body)) <= limits.MaxInputBytes {
		t.Fatalf("expected PNG larger than MaxInputBytes (%d), got %s (%d bytes)", limits.MaxInputBytes, resp.ContentType, len(resp.Body))
	}
	if _, err := srv.ImageAsBase64(ctx, "small.jpg", glide.Params{"fm": "png"}); err != nil {
		t.Fatalf("ImageAsBase64 failed with tight MaxInputBytes: %v", err)
	}

	// Tight MaxOutputBytes must reject BEFORE writing to cache.
	tightOut := glide.DefaultLimits()
	tightOut.MaxOutputBytes = 128
	srvTight, err := glide.NewServer(glide.ServerConfig{
		Source: src,
		Cache:  glide.NewMemoryFilesystem(),
		Limits: tightOut,
	})
	if err != nil {
		t.Fatalf("NewServer tight output: %v", err)
	}
	if _, err := srvTight.MakeImage(ctx, "small.jpg", glide.Params{"fm": "png"}); !errors.Is(err, glide.ErrLimitExceeded) {
		t.Fatalf("tight MaxOutputBytes err = %v, want ErrLimitExceeded", err)
	}
	cached, _ := srvTight.CacheFileExists(ctx, "small.jpg", glide.Params{"fm": "png"})
	if cached {
		t.Fatal("oversized output was written to cache")
	}

	// Tight MaxOutputBytes must ALSO reject an already-warm cached variant on read.
	srvTightWarm, err := glide.NewServer(glide.ServerConfig{
		Source: src,
		Cache:  cache, // shares warm cache populated by srv above
		Limits: tightOut,
	})
	if err != nil {
		t.Fatalf("NewServer tight warm: %v", err)
	}
	if _, err := srvTightWarm.ImageResponse(ctx, "small.jpg", glide.Params{"fm": "png"}); !errors.Is(err, glide.ErrLimitExceeded) {
		t.Fatalf("warm cache hit over MaxOutputBytes err = %v, want ErrLimitExceeded", err)
	}
	if _, err := srvTightWarm.ImageAsBase64(ctx, "small.jpg", glide.Params{"fm": "png"}); !errors.Is(err, glide.ErrLimitExceeded) {
		t.Fatalf("warm cache base64 over MaxOutputBytes err = %v, want ErrLimitExceeded", err)
	}

	// Lowering MaxImageSize must not serve a warm oversized cached image from a higher cap.
	srvBig, err := glide.NewServer(glide.ServerConfig{
		Source:       src,
		Cache:        cache,
		MaxImageSize: 10_000,
	})
	if err != nil {
		t.Fatalf("NewServer big max: %v", err)
	}
	respBig, err := srvBig.ImageResponse(ctx, "small.jpg", glide.Params{"w": "40", "h": "40", "fit": "stretch", "fm": "png"})
	if err != nil {
		t.Fatalf("srvBig ImageResponse: %v", err)
	}
	imgBig, _ := image.Read(respBig.Body)
	if imgBig.Width()*imgBig.Height() != 1600 {
		t.Fatalf("srvBig area = %d, want 1600", imgBig.Width()*imgBig.Height())
	}

	srvSmall, err := glide.NewServer(glide.ServerConfig{
		Source:       src,
		Cache:        cache,
		MaxImageSize: 100,
	})
	if err != nil {
		t.Fatalf("NewServer small max: %v", err)
	}
	respSmall, err := srvSmall.ImageResponse(ctx, "small.jpg", glide.Params{"w": "40", "h": "40", "fit": "stretch", "fm": "png"})
	if err != nil {
		t.Fatalf("srvSmall ImageResponse: %v", err)
	}
	imgSmall, _ := image.Read(respSmall.Body)
	if imgSmall.Width()*imgSmall.Height() > 100 {
		t.Fatalf("lowered MaxImageSize=100 served warm oversized %dx%d image", imgSmall.Width(), imgSmall.Height())
	}
}

func TestServerCoalescesConcurrentColdRenders(t *testing.T) {
	ctx := context.Background()
	src := &countingFS{Filesystem: glide.NewMemoryFilesystem()}
	cache := glide.NewMemoryFilesystem()
	if err := src.Filesystem.Write(ctx, "cat.png", makeSyntheticPNG(t, 40, 20)); err != nil {
		t.Fatalf("write source: %v", err)
	}

	coord := glide.NewRenderCoordinator(2)
	srv1, err := glide.NewServer(glide.ServerConfig{
		Source:         src,
		Cache:          cache,
		CacheNamespace: "shared-render",
		Coordinator:    coord,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := srv1.MakeImage(ctx, "cat.png", glide.Params{"w": "20", "blur": "4", "fm": "png"})
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MakeImage error: %v", err)
		}
	}
	// CountingFS increments once for FileExists and once for Read = 2 total ops for a single cold render.
	if got := src.reads.Load(); got != 2 {
		t.Fatalf("expected coalesced single cold render (2 source ops), got %d", got)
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
