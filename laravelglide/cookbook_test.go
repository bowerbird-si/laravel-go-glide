package laravelglide_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-glide/laravelglide"
	"github.com/bowerbird-si/laravel-go-image"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"
)

func TestCookbookSignedPresetsAndInvalidation(t *testing.T) {
	const signKey = "cookbook-secret-key-at-least-32-bytes"
	pkg := laravelglide.New(func(cfg *laravelglide.Config) {
		cfg.SignKey = signKey
		cfg.Defaults = glide.Params{"fm": "webp", "q": "80"}
		cfg.Presets = map[string]glide.Params{
			"thumb": {"w": "160", "h": "160", "fit": "cover"},
			"hero":  {"w": "1200", "h": "600", "fit": "crop-50-35"},
		}
	})

	app := makeTestApp(t, pkg, nil)
	ctx := app.Context(context.Background())

	if err := storage.Put(ctx, "photos/banner.png", makeSyntheticPNG(t, 80, 40)); err != nil {
		t.Fatalf("storage.Put: %v", err)
	}

	thumbURL, err := laravelglide.URL(ctx, "photos/banner.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("laravelglide.URL: %v", err)
	}

	client := webtest.New(t, app)
	res := client.Get(thumbURL).AssertStatus(http.StatusOK)
	res.AssertHeader("Content-Type", "image/webp")
	res.AssertHeader("X-Content-Type-Options", "nosniff")

	out, err := image.Read([]byte(res.Body))
	if err != nil {
		t.Fatalf("decode webp: %v", err)
	}
	if out.Width() != 160 || out.Height() != 160 {
		t.Fatalf("thumb dims = %dx%d, want 160x160", out.Width(), out.Height())
	}

	// Replace image and invalidate cached variants (Recipe 3).
	if err := storage.Put(ctx, "photos/banner.png", makeSyntheticPNG(t, 60, 60)); err != nil {
		t.Fatalf("replace image: %v", err)
	}
	srv, err := laravelglide.ServerFrom(ctx)
	if err != nil {
		t.Fatalf("ServerFrom: %v", err)
	}
	if err := srv.DeleteCache(ctx, "photos/banner.png"); err != nil {
		t.Fatalf("DeleteCache: %v", err)
	}
	exists, err := srv.CacheFileExists(ctx, "photos/banner.png", glide.Params{"p": "thumb"})
	if err != nil || exists {
		t.Fatalf("expected cache miss after DeleteCache, got (%v, %v)", exists, err)
	}
}

func TestCookbookWatermarksDisk(t *testing.T) {
	const signKey = "cookbook-watermark-key-32-bytes!!"
	srcDir := t.TempDir()
	wmDir := t.TempDir()

	pkg := laravelglide.New(func(cfg *laravelglide.Config) {
		cfg.SignKey = signKey
		cfg.SourceDisk = "local"
		cfg.CacheDisk = "local"
		cfg.WatermarksDisk = "watermarks"
		cfg.Presets = map[string]glide.Params{
			"preview": {
				"w":         "60",
				"mark":      "badge.png",
				"markw":     "20w",
				"markpad":   "2",
				"markpos":   "bottom-right",
				"markalpha": "65",
				"fm":        "png",
			},
		}
	})

	env := config.NewEnv(map[string]string{
		"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"APP_URL":          "https://example.com",
		"SESSION_DRIVER":   "memory",
		"CACHE_STORE":      "memory",
		"QUEUE_CONNECTION": "sync",
	})
	app, err := laravel.New(laravel.Options{
		Env: env,
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local":      config.LocalDisk{Root: srcDir},
				"watermarks": config.LocalDisk{Root: wmDir},
			}
		},
		Packages: []laravel.Package{pkg},
	})
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	ctx := app.Context(context.Background())
	if err := storage.Use("local").Put(ctx, "products/item.png", makeSyntheticPNG(t, 80, 40)); err != nil {
		t.Fatalf("put product: %v", err)
	}
	if err := storage.Use("watermarks").Put(ctx, "badge.png", makeSyntheticPNG(t, 16, 16)); err != nil {
		t.Fatalf("put watermark: %v", err)
	}

	signedURL, err := laravelglide.URL(ctx, "products/item.png", glide.Params{"p": "preview"})
	if err != nil {
		t.Fatalf("URL: %v", err)
	}
	client := webtest.New(t, app)
	res := client.Get(signedURL).AssertStatus(http.StatusOK)
	res.AssertHeader("Content-Type", "image/png")
}

func TestCookbookStandaloneNetHTTP(t *testing.T) {
	sourceDir := t.TempDir()
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceDir, "sample.png"), makeSyntheticPNG(t, 40, 20), 0o600); err != nil {
		t.Fatalf("write sample: %v", err)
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

	signer, err := glide.NewSignature("standalone-secret-key-32-bytes!!")
	if err != nil {
		t.Fatalf("NewSignature: %v", err)
	}
	srv, err := glide.NewServer(glide.ServerConfig{
		Source:           srcFS,
		Cache:            cacheFS,
		BaseURL:          "img",
		Signer:           signer,
		RequireSignature: true,
		MaxImageSize:     2_000_000,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/img/", srv)

	urls := glide.NewURLBuilder("/img", signer)
	signedURL, err := urls.GetURL("sample.png", glide.Params{"w": "20", "fm": "png"})
	if err != nil {
		t.Fatalf("GetURL: %v", err)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, signedURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", rec.Header().Get("Content-Type"))
	}
}
