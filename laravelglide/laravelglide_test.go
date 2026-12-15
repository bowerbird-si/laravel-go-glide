package laravelglide_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-glide/laravelglide"
	"github.com/bowerbird-si/laravel-go-image"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"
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

	// Seed source images, including one with spaces and literal "%".
	if err := storage.Put(ctx, "avatars/user.png", makeSyntheticPNG(t, 40, 40)); err != nil {
		t.Fatalf("storage.Put: %v", err)
	}
	if err := storage.Put(ctx, "avatars/photo 100%.png", makeSyntheticPNG(t, 40, 40)); err != nil {
		t.Fatalf("storage.Put percent: %v", err)
	}

	signedURL, err := laravelglide.URL(ctx, "avatars/user.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("laravelglide.URL: %v", err)
	}

	client := webtest.New(t, app)

	// Unsigned request must be rejected with 403 Forbidden.
	client.Get("/img/avatars/user.png?p=thumb").AssertStatus(http.StatusForbidden)

	// Tampered signature must be rejected with 403 Forbidden.
	client.Get(signedURL + "&w=100").AssertStatus(http.StatusForbidden)

	// Malformed query must be rejected with 400 Bad Request.
	client.Get("/img/avatars/user.png?w=%zz&s=abc").AssertStatus(http.StatusBadRequest)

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

	// Literal "%" filename round-trips cleanly through URL helper and Serve.
	pctURL, err := laravelglide.URL(ctx, "avatars/photo 100%.png", glide.Params{"p": "thumb"})
	if err != nil {
		t.Fatalf("URL percent: %v", err)
	}
	client.Get(pctURL).AssertStatus(http.StatusOK).AssertHeader("Content-Type", "image/png")

	// Conditional GET with matching ETag returns 304 Not Modified.
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	client.WithHeader("If-None-Match", etag).Get(signedURL).AssertStatus(http.StatusNotModified)
}

func TestCustomControllerResponseForRequestEnforcesSignature(t *testing.T) {
	baseDir := t.TempDir()
	pkg := laravelglide.New(func(cfg *laravelglide.Config) {
		cfg.SignKey = "custom-controller-secret-key-32b"
		cfg.RegisterRoute = false
		cfg.BaseURL = "/custom-img"
		cfg.CacheWithFileExtensions = true
	})

	env := config.NewEnv(map[string]string{
		"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"APP_URL":          "https://example.com",
		"SESSION_DRIVER":   "memory",
		"CACHE_STORE":      "memory",
		"QUEUE_CONNECTION": "sync",
	})
	app, err := laravel.New(laravel.Options{
		Env:    env,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local": config.LocalDisk{Root: baseDir},
			}
		},
		Packages: []laravel.Package{pkg},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Get("/custom-img/{path...}", func(r *web.Request) *web.Response {
					return laravelglide.ResponseForRequest(r)
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	ctx := app.Context(context.Background())
	// PNG uploaded with .jpg extension must still be served as image/png.
	if err := storage.Put(ctx, "photo.jpg", makeSyntheticPNG(t, 24, 24)); err != nil {
		t.Fatalf("storage.Put: %v", err)
	}

	client := webtest.New(t, app)
	// Missing and invalid signatures must be rejected with 403 BEFORE touching storage
	// (even for a non-existent path that would otherwise return 404, leaving cache empty).
	client.Get("/custom-img/photo.jpg?w=12").AssertStatus(http.StatusForbidden)
	client.Get("/custom-img/photo.jpg?w=12&s=bad").AssertStatus(http.StatusForbidden)
	client.Get("/custom-img/does-not-exist.jpg?w=12&s=bad").AssertStatus(http.StatusForbidden)
	if entries, err := os.ReadDir(filepath.Join(baseDir, "glide-cache")); err == nil && len(entries) != 0 {
		t.Fatalf("unauthorized request created cache entries: %v", entries)
	}
	// Trusted DirectResponse on the same missing file touches storage and returns ErrFileNotFound.
	if _, err := laravelglide.DirectResponse(ctx, "/custom-img/does-not-exist.jpg", glide.Params{"w": "12"}); !errors.Is(err, glide.ErrFileNotFound) {
		t.Fatalf("DirectResponse missing err = %v, want ErrFileNotFound", err)
	}

	signedURL, err := laravelglide.URL(ctx, "photo.jpg", glide.Params{"w": "12"})
	if err != nil {
		t.Fatalf("URL: %v", err)
	}
	client.Get(signedURL).AssertStatus(http.StatusOK).AssertHeader("Content-Type", "image/png")
}

func TestRelativeLocalRootsAcrossAppsDoNotShareCacheAndEscapedBaseURL(t *testing.T) {
	sharedCacheDir := t.TempDir()
	appBaseA := t.TempDir()
	appBaseB := t.TempDir()

	makeAppWithBase := func(appBase string, baseURL, routePrefix string, extraDisks map[string]config.Disk) *laravel.App {
		t.Helper()
		env := config.NewEnv(map[string]string{
			"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
			"APP_URL":          "https://example.com",
			"SESSION_DRIVER":   "memory",
			"CACHE_STORE":      "memory",
			"QUEUE_CONNECTION": "sync",
		})
		app, err := laravel.New(laravel.Options{
			Env:    env,
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Configure: func(cfg *config.Config, _ *config.Env) {
				cfg.App.BasePath = appBase
				cfg.Filesystems.Default = "source"
				cfg.Filesystems.Disks = map[string]config.Disk{
					"source": config.LocalDisk{Root: "uploads"}, // relative to App.BasePath
					"cache":  config.LocalDisk{Root: sharedCacheDir},
				}
				for k, v := range extraDisks {
					cfg.Filesystems.Disks[k] = v
				}
			},
			Packages: []laravel.Package{
				laravelglide.New(func(cfg *laravelglide.Config) {
					cfg.SourceDisk = "source"
					cfg.CacheDisk = "cache"
					cfg.SignKey = "shared-test-key"
					cfg.BaseURL = baseURL
					cfg.RoutePrefix = routePrefix
				}),
			},
		})
		if err != nil {
			t.Fatalf("laravel.New(%s): %v", appBase, err)
		}
		t.Cleanup(func() { _ = app.Close() })
		return app
	}

	appA := makeAppWithBase(appBaseA, "/img", "/img", nil)
	appB := makeAppWithBase(appBaseB, "/img", "/img", nil)

	// Write distinct solid-color PNGs at the same relative key "same.png" in appA and appB.
	imgRed, _ := image.Create(16, 16)
	imgRed.Fill(image.ColorRGB(230, 20, 20))
	redBytes, _ := imgRed.ToPNG()

	imgBlue, _ := image.Create(16, 16)
	imgBlue.Fill(image.ColorRGB(20, 20, 230))
	blueBytes, _ := imgBlue.ToPNG()

	ctxA := appA.Context(context.Background())
	ctxB := appB.Context(context.Background())
	if err := storage.Use("source").Put(ctxA, "same.png", redBytes.Bytes()); err != nil {
		t.Fatalf("put appA: %v", err)
	}
	if err := storage.Use("source").Put(ctxB, "same.png", blueBytes.Bytes()); err != nil {
		t.Fatalf("put appB: %v", err)
	}

	urlA, err := laravelglide.URL(ctxA, "same.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("urlA: %v", err)
	}
	urlB, err := laravelglide.URL(ctxB, "same.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("urlB: %v", err)
	}

	resA := webtest.New(t, appA).Get(urlA).AssertStatus(http.StatusOK)
	resB := webtest.New(t, appB).Get(urlB).AssertStatus(http.StatusOK)
	gotA, _ := image.Read([]byte(resA.Body))
	gotB, _ := image.Read([]byte(resB.Body))
	cA, _ := gotA.PickColor(4, 4)
	cB, _ := gotB.PickColor(4, 4)
	if cA.R < 200 || cB.B < 200 {
		t.Fatalf("cross-app shared cache collision: appA=%+v appB=%+v", cA, cB)
	}

	// Escaped root-relative BaseURL ("/my%2Dimg") must decode consistently for signing and storage.
	appEsc := makeAppWithBase(t.TempDir(), "/my%2Dimg", "/my-img", nil)
	ctxEsc := appEsc.Context(context.Background())
	if err := storage.Use("source").Put(ctxEsc, "pic.png", redBytes.Bytes()); err != nil {
		t.Fatalf("put appEsc: %v", err)
	}
	escURL, err := laravelglide.URL(ctxEsc, "pic.png", glide.Params{"w": "8", "fm": "png"})
	if err != nil {
		t.Fatalf("URL escaped base: %v", err)
	}
	webtest.New(t, appEsc).Get(escURL).AssertStatus(http.StatusOK).AssertHeader("Content-Type", "image/png")

	// Overlapping diamond ReadThroughDisk DAG with PromoteNever must validate cleanly in O(V+E).
	leafDir := t.TempDir()
	appDAG := makeAppWithBase(t.TempDir(), "/img", "/img", map[string]config.Disk{
		"leaf":   config.LocalDisk{Root: leafDir},
		"mid1":   config.ReadThroughDisk{Primary: "leaf", Fallback: "leaf", Promotion: config.PromoteNever},
		"mid2":   config.ReadThroughDisk{Primary: "mid1", Fallback: "mid1", Promotion: config.PromoteNever},
		"source": config.ReadThroughDisk{Primary: "mid2", Fallback: "mid2", Promotion: config.PromoteNever},
	})
	if _, err := laravelglide.ServerFrom(appDAG.Context(context.Background())); err != nil {
		t.Fatalf("diamond ReadThroughDisk ServerFrom: %v", err)
	}
}

func TestUnknownDiskAndPromotingReadThroughRejectedAtRegistration(t *testing.T) {
	baseDir := t.TempDir()
	fallbackDir := t.TempDir()
	env := config.NewEnv(map[string]string{
		"APP_KEY":          "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"APP_URL":          "https://example.com",
		"SESSION_DRIVER":   "memory",
		"CACHE_STORE":      "memory",
		"QUEUE_CONNECTION": "sync",
	})

	// Unknown named disk must fail fast during Register (not lazily panic later).
	_, err := laravel.New(laravel.Options{
		Env:    env,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local": config.LocalDisk{Root: baseDir},
			}
		},
		Packages: []laravel.Package{
			laravelglide.New(func(cfg *laravelglide.Config) {
				cfg.SourceDisk = "does-not-exist"
			}),
		},
	})
	if !errors.Is(err, glide.ErrInvalidConfig) {
		t.Fatalf("unknown disk err = %v, want ErrInvalidConfig", err)
	}

	// Promoting ReadThroughDisk must be rejected at Register.
	_, err = laravel.New(laravel.Options{
		Env:    env,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local":    config.LocalDisk{Root: baseDir},
				"fallback": config.LocalDisk{Root: fallbackDir},
				"rt": config.ReadThroughDisk{
					Primary:   "local",
					Fallback:  "fallback",
					Promotion: config.PromoteBestEffort,
				},
			}
		},
		Packages: []laravel.Package{
			laravelglide.New(func(cfg *laravelglide.Config) {
				cfg.SourceDisk = "rt"
			}),
		},
	})
	if !errors.Is(err, glide.ErrInvalidConfig) {
		t.Fatalf("promoting ReadThroughDisk err = %v, want ErrInvalidConfig", err)
	}

	// ReadThroughDisk with PromoteNever must succeed.
	app, err := laravel.New(laravel.Options{
		Env:    env,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Default = "local"
			cfg.Filesystems.Disks = map[string]config.Disk{
				"local":    config.LocalDisk{Root: baseDir},
				"fallback": config.LocalDisk{Root: fallbackDir},
				"rt": config.ReadThroughDisk{
					Primary:   "local",
					Fallback:  "fallback",
					Promotion: config.PromoteNever,
				},
			}
		},
		Packages: []laravel.Package{
			laravelglide.New(func(cfg *laravelglide.Config) {
				cfg.SourceDisk = "rt"
			}),
		},
	})
	if err != nil {
		t.Fatalf("PromoteNever ReadThroughDisk should succeed, got %v", err)
	}
	_ = app.Close()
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
		"GLIDE_CACHE_NAMESPACE":            "tenant-z",
		"GLIDE_SIGN_KEY":                   "env-secret-key",
		"GLIDE_MAX_IMAGE_SIZE":             "1000000",
		"GLIDE_MAX_DIMENSION":              "2048",
		"GLIDE_MAX_OUTPUT_BYTES":           "16777216",
		"GLIDE_MAX_CONCURRENT_RENDERS":     "6",
		"GLIDE_MAX_BLUR":                   "16",
		"GLIDE_MAX_DPR":                    "4",
		"GLIDE_CACHE_WITH_FILE_EXTENSIONS": "true",
		"GLIDE_SIGNATURE_ALGORITHM":        "md5-compat",
	})
	ctx := app.Context(context.Background())
	cfg := laravelglide.ConfigFrom(ctx)
	if cfg.BaseURL != "/media" || cfg.CachePathPrefix != "thumbs" || cfg.CacheNamespace != "tenant-z" ||
		cfg.MaxImageSize != 1000000 || cfg.Limits.MaxDimension != 2048 ||
		cfg.Limits.MaxOutputBytes != 16777216 || cfg.Limits.MaxConcurrentRenders != 6 ||
		cfg.Limits.MaxBlur != 16 || cfg.Limits.MaxDPR != 4 ||
		!cfg.CacheWithFileExtensions || cfg.SignatureAlgorithm != glide.AlgorithmGlideCompat {
		t.Fatalf("unexpected env config: %+v", cfg)
	}
}
