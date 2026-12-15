package laravelglide

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-glide"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

// Package installs Glide configuration, storage disk integration, signed URL
// helpers, and the optional image route in a Laravel for Go application.
// Its zero value installs DefaultConfig().
type Package struct {
	configure []func(cfg *Config)
}

// New constructs a Laravel for Go package for Glide. Configuration callbacks
// run in order after GLIDE_* environment variables have been read.
func New(configure ...func(cfg *Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

// Register installs the Glide service and, when Config.RegisterRoute is true,
// mounts the image route on the bare router.
func (p *Package) Register(app *laravel.Registrar) error {
	if p == nil {
		return errors.New("laravelglide: package is nil")
	}

	cfg := DefaultConfig()
	if err := cfg.readFrom(app.Env()); err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}
	for _, change := range p.configure {
		if change != nil {
			change(&cfg)
		}
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}

	signer, err := cfg.Signer()
	if err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}

	svc := &service{
		config: cfg.Clone(),
		signer: signer,
		urls:   glide.NewURLBuilder(cfg.BaseURL, signer),
	}
	app.Services(svc)

	if cfg.RegisterRoute {
		prefix := "/" + strings.Trim(cfg.RoutePrefix, "/")
		pattern := prefix + "/{path...}"
		if prefix == "/" {
			pattern = "/{path...}"
		}
		routeName := cfg.RouteName
		app.Bare(func(route *routing.Router, _ *config.Config) {
			r := route.Get(pattern, Serve)
			if routeName != "" {
				r.Name(routeName)
			}
		})
	}

	return nil
}

type service struct {
	config Config
	signer glide.Signer
	urls   *glide.URLBuilder
}

// ConfigFrom returns a copy of the registered Glide configuration for ctx.
func ConfigFrom(ctx context.Context) Config {
	return laravel.ServicesOf[*service](ctx).config.Clone()
}

// URL builds a Glide URL (signed when GLIDE_SIGN_KEY / SignKey is configured)
// for imagePath and params using the registered BaseURL and Signer.
func URL(ctx context.Context, imagePath string, params glide.Params) (string, error) {
	svc := laravel.ServicesOf[*service](ctx)
	return svc.urls.GetURL(imagePath, params)
}

// ServerFrom constructs a *glide.Server wired to the application's configured
// Laravel storage disks from ctx.
func ServerFrom(ctx context.Context) (*glide.Server, error) {
	svc := laravel.ServicesOf[*service](ctx)
	cfg := svc.config

	srcDisk := resolveDisk(ctx, cfg.SourceDisk)
	if srcDisk == nil {
		return nil, fmt.Errorf("%w: source storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.SourceDisk)
	}
	cacheDisk := resolveDisk(ctx, cfg.CacheDisk)
	if cacheDisk == nil {
		return nil, fmt.Errorf("%w: cache storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.CacheDisk)
	}

	srcFS, err := NewStorageFilesystem(srcDisk)
	if err != nil {
		return nil, err
	}
	cacheFS, err := NewStorageFilesystem(cacheDisk)
	if err != nil {
		return nil, err
	}

	var wmFS glide.Filesystem
	if cfg.WatermarksDisk != "" {
		wmDisk := resolveDisk(ctx, cfg.WatermarksDisk)
		if wmDisk == nil {
			return nil, fmt.Errorf("%w: watermarks storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.WatermarksDisk)
		}
		wmFS, err = NewStorageFilesystem(wmDisk)
		if err != nil {
			return nil, err
		}
	}

	baseURLPath := extractPathPrefix(cfg.BaseURL)
	return glide.NewServer(glide.ServerConfig{
		Source:                  srcFS,
		SourcePathPrefix:        cfg.SourcePathPrefix,
		Cache:                   cacheFS,
		CachePathPrefix:         cfg.CachePathPrefix,
		Watermarks:              wmFS,
		WatermarksPathPrefix:    cfg.WatermarksPathPrefix,
		BaseURL:                 baseURLPath,
		Defaults:                cfg.Defaults,
		Presets:                 cfg.Presets,
		GroupCacheInFolders:     glide.Bool(cfg.GroupCacheInFolders),
		CacheWithFileExtensions: cfg.CacheWithFileExtensions,
		MaxImageSize:            cfg.MaxImageSize,
		Limits:                  cfg.Limits,
		Signer:                  svc.signer,
		RequireSignature:        cfg.RequireSignature,
	})
}

// Response generates (or loads from cache) the image for imagePath and params
// and wraps it in a *web.Response with caching and security headers.
func Response(ctx context.Context, imagePath string, params glide.Params) (*web.Response, error) {
	srv, err := ServerFrom(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := srv.ImageResponse(ctx, imagePath, params)
	if err != nil {
		return nil, err
	}
	return intoWebResponse(resp, true), nil
}

// Serve is the Laravel for Go web.Handler serving Glide image URLs.
// It rejects duplicate query keys and verifies signatures in constant time
// BEFORE resolving paths, touching storage disks, or decoding image bytes.
func Serve(r *web.Request) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	svc := laravel.ServicesOf[*service](r)

	// Reject duplicate query parameter keys (HTTP parameter pollution).
	query := r.URL.Query()
	for _, vals := range query {
		if len(vals) > 1 {
			return web.Abort(http.StatusBadRequest)
		}
	}
	params := glide.ParamsFromQuery(query)

	// Verify signature FIRST in constant time before any disk or decode work.
	if svc.signer != nil {
		if err := svc.signer.ValidateRequest(r.URL.Path, params); err != nil {
			return web.Abort(http.StatusForbidden)
		}
	} else if svc.config.RequireSignature {
		return web.Abort(http.StatusForbidden)
	}

	// Reject encoded path separators or backslashes in raw URL paths.
	if r.URL.RawPath != "" {
		lowerRaw := strings.ToLower(r.URL.RawPath)
		if strings.Contains(lowerRaw, "%2f") || strings.Contains(lowerRaw, "%5c") {
			return web.Abort(http.StatusBadRequest)
		}
	}

	srv, err := ServerFrom(r)
	if err != nil {
		return web.Abort(glide.HTTPStatusForError(err))
	}

	resp, err := srv.ImageResponse(r, r.URL.Path, params)
	if err != nil {
		return web.Abort(glide.HTTPStatusForError(err))
	}

	if checkNotModified(r.Request, resp.ETag, resp.LastModified) {
		hdr := responseHeaders(resp, false)
		return &web.Response{
			Status: http.StatusNotModified,
			Header: hdr,
		}
	}

	return intoWebResponse(resp, r.Method == http.MethodGet)
}

func resolveDisk(ctx context.Context, name string) *storage.Disk {
	if name == "" {
		return storage.From(ctx)
	}
	return storage.Use(name)
}

func extractPathPrefix(baseURL string) string {
	if baseURL == "" {
		return ""
	}
	if strings.HasPrefix(baseURL, "//") {
		baseURL = "http:" + baseURL
	}
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Host != "" {
		return strings.Trim(parsed.Path, "/")
	}
	return strings.Trim(baseURL, "/")
}

func responseHeaders(resp *glide.Response, includeLength bool) http.Header {
	hdr := make(http.Header)
	hdr.Set("Content-Type", resp.ContentType)
	hdr.Set("Cache-Control", resp.CacheControl)
	hdr.Set("Expires", resp.Expires)
	hdr.Set("ETag", resp.ETag)
	hdr.Set("X-Content-Type-Options", "nosniff")
	if !resp.LastModified.IsZero() {
		hdr.Set("Last-Modified", resp.LastModified.Format(http.TimeFormat))
	}
	if includeLength {
		hdr.Set("Content-Length", strconv.FormatInt(resp.ContentLen, 10))
	}
	return hdr
}

func intoWebResponse(resp *glide.Response, includeBody bool) *web.Response {
	var body []byte
	if includeBody {
		body = resp.Body
	}
	return &web.Response{
		Status: http.StatusOK,
		Header: responseHeaders(resp, true),
		Body:   body,
	}
}

func checkNotModified(r *http.Request, etag string, lastMod time.Time) bool {
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		for _, tag := range strings.Split(inm, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" || tag == etag || strings.TrimPrefix(tag, "W/") == etag {
				return true
			}
		}
		return false
	}
	if ims := r.Header.Get("If-Modified-Since"); ims != "" && !lastMod.IsZero() {
		if t, err := http.ParseTime(ims); err == nil {
			if !lastMod.After(t) {
				return true
			}
		}
	}
	return false
}
