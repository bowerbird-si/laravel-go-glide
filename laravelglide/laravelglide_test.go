package laravelglide_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-glide/laravelglide"
	"github.com/bowerbird-si/laravel-go-image"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"
)

func makeTestApp(t *testing.T, pkg laravel.Package, vars map[string]string) *laravel.App {
	t.Helper()
	baseDir := t.TempDir()
	env := config.NewEnv(map[string]string{
		"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"APP_URL":          "https://example.com",
		"SESSION_DRIVER":   "memory",
		"CACHE_STORE":      "memory",
		"QUEUE_CONNECTION": "sync",
	}).With(vars)
	app, err := laravel.New(laravel.Options{
		Env:    env,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Configure: func(cfg *config.Config, _ *config.Env) {
			if cfg.Filesystems.Disks == nil {
				cfg.Filesystems.Disks = map[string]config.Disk{}
			}
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks["local"] = config.LocalDisk{
				Root: baseDir,
			}
		},
		Packages: []laravel.Package{pkg},
	})
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Errorf("app.Close: %v", err)
		}
	})
	return app
}

func makeSyntheticPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img, err := image.Create(w, h)
	if err != nil {
		t.Fatalf("image.Create: %v", err)
	}
	img.Fill(image.ColorRGB(30, 140, 210))
	enc, err := img.ToPNG()
	if err != nil {
		t.Fatalf("ToPNG: %v", err)
	}
	return enc.Bytes()
}

func TestPackageRegistrationAndSignedRoute(t *testing.T) {
	pkg := laravelglide.New(func(cfg *laravelglide.Config) {
		cfg.SignKey = "test-laravel-glide-secret-key-32b"
		cfg.Defaults = glide.Params{"fm": "png"}
		cfg.Presets = map[string]glide.Params{
			"thumb": {"w": "20", "h": "20", "fit": "cover"},
		}
	})

	app := makeTestApp(t, pkg, nil)
	ctx := app.Context(context.Background())

	// Seed source image onto default storage disk.
	if err := storage.Put(ctx, "avatars/user.png", makeSyntheticPNG(t, 40, 40)); err != nil {
		t.Fatalf("storage.Put: %v", err)
	}

	// Build signed URL using URL helper.
	signedURL, err := laravelglide.URL(ctx, "avatars/user.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("laravelglide.URL: %v", err)
	}

	client := webtest.New(t, app)

	// Unsigned request must be rejected with 403 Forbidden.
	client.Get("/img/avatars/user.png?p=thumb").AssertStatus(http.StatusForbidden)

	// Tampered signature must be rejected with 403 Forbidden.
	client.Get(signedURL + "&w=100").AssertStatus(http.StatusForbidden)

	// Signed request returns 200 with resized PNG and caching/security headers.
	res := client.Get(signedURL).AssertStatus(http.StatusOK)
	res.AssertHeader("Content-Type", "image/png")
	res.AssertHeader("Cache-Control", "max-age=31536000, public")
	res.AssertHeader("X-Content-Type-Options", "nosniff")

	out, err := image.Read([]byte(res.Body))
	if err != nil {
		t.Fatalf("decode response PNG: %v", err)
	}
	if out.Width() != 20 || out.Height() != 20 {
		t.Fatalf("output dims = %dx%d, want 20x20", out.Width(), out.Height())
	}

	// Conditional GET with matching ETag returns 304 Not Modified.
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	client.WithHeader("If-None-Match", etag).Get(signedURL).AssertStatus(http.StatusNotModified)
}

func TestFailClosedWithoutSignKey(t *testing.T) {
	app := makeTestApp(t, &laravelglide.Package{}, nil)
	client := webtest.New(t, app)
	client.Get("/img/anything.png?w=50").AssertStatus(http.StatusForbidden)
}

func TestEnvironmentConfiguration(t *testing.T) {
	app := makeTestApp(t, laravelglide.New(), map[string]string{
		"GLIDE_BASE_URL":                   "/media",
		"GLIDE_ROUTE_PREFIX":               "/media",
		"GLIDE_CACHE_PATH_PREFIX":          "thumbs",
		"GLIDE_SIGN_KEY":                   "env-secret-key",
		"GLIDE_MAX_IMAGE_SIZE":             "1000000",
		"GLIDE_MAX_DIMENSION":              "2048",
		"GLIDE_MAX_BLUR":                   "16",
		"GLIDE_MAX_DPR":                    "4",
		"GLIDE_CACHE_WITH_FILE_EXTENSIONS": "true",
		"GLIDE_SIGNATURE_ALGORITHM":        "md5-compat",
	})
	ctx := app.Context(context.Background())
	cfg := laravelglide.ConfigFrom(ctx)
	if cfg.BaseURL != "/media" || cfg.CachePathPrefix != "thumbs" || cfg.MaxImageSize != 1000000 ||
		cfg.Limits.MaxDimension != 2048 || cfg.Limits.MaxBlur != 16 || cfg.Limits.MaxDPR != 4 ||
		!cfg.CacheWithFileExtensions || cfg.SignatureAlgorithm != glide.AlgorithmGlideCompat {
		t.Fatalf("unexpected env config: %+v", cfg)
	}
}
