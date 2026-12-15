package laravelglide

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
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

// Register validates storage disks (rejecting unknown disks and promoting
// ReadThroughDisk configurations), installs the Glide service with a shared
// render coordinator, and mounts the bare GET image route when RegisterRoute is true.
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

	appCfg := app.Config()
	fsCfg := appCfg.Filesystems
	basePath := appCfg.App.BasePath
	memo := make(map[string]string, len(fsCfg.Disks))
	srcDiskName, srcScope, err := validateDiskConfig("source", cfg.SourceDisk, fsCfg, basePath, memo)
	if err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}
	cacheDiskName, cacheScope, err := validateDiskConfig("cache", cfg.CacheDisk, fsCfg, basePath, memo)
	if err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}
	var wmDiskName, wmScope string
	if cfg.WatermarksDisk != "" {
		wmDiskName, wmScope, err = validateDiskConfig("watermarks", cfg.WatermarksDisk, fsCfg, basePath, memo)
		if err != nil {
			return fmt.Errorf("laravelglide: %w", err)
		}
	}

	signer, err := cfg.Signer()
	if err != nil {
		return fmt.Errorf("laravelglide: %w", err)
	}

	svc := &service{
		config:        cfg.Clone(),
		registeredCfg: appCfg,
		signer:        signer,
		urls:          glide.NewURLBuilder(cfg.BaseURL, signer),
		coordinator:   glide.NewRenderCoordinator(cfg.Limits.MaxConcurrentRenders),
		srcDiskName:   srcDiskName,
		srcScopeID:    srcScope,
		cacheDiskName: cacheDiskName,
		cacheScopeID:  cacheScope,
		wmDiskName:    wmDiskName,
		wmScopeID:     wmScope,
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

// validateDiskConfig checks that diskName (or fsCfg.Default when empty) exists
// in fsCfg.Disks, rejects promoting ReadThroughDisk chains (which can spool
// unbounded fallback objects before GetWithLimit enforces byte caps), and
// returns a fixed-size canonical scope digest for cache isolation.
func validateDiskConfig(role, diskName string, fsCfg config.Filesystems, basePath string, memo map[string]string) (string, string, error) {
	resolved := diskName
	if resolved == "" {
		resolved = fsCfg.Default
	}
	if resolved == "" {
		return "", "", fmt.Errorf("%w: %s storage disk is not configured", glide.ErrInvalidConfig, role)
	}
	if _, ok := fsCfg.Disks[resolved]; !ok {
		return "", "", fmt.Errorf("%w: %s storage disk %q is not defined in config.Filesystems.Disks", glide.ErrInvalidConfig, role, resolved)
	}
	scope, err := inspectDiskChain(role, resolved, basePath, fsCfg.Disks, map[string]bool{}, memo)
	if err != nil {
		return "", "", err
	}
	return resolved, scope, nil
}

func resolveLocalDiskRoot(root, basePath string) string {
	if !filepath.IsAbs(root) {
		root = filepath.Join(basePath, root)
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return filepath.Clean(root)
}

func hashDiskScope(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func inspectDiskChain(role, name, basePath string, disks map[string]config.Disk, seen map[string]bool, memo map[string]string) (string, error) {
	if cached, ok := memo[name]; ok {
		return cached, nil
	}
	if seen[name] {
		return "", fmt.Errorf("%w: cyclic storage disk reference %q", glide.ErrInvalidConfig, name)
	}
	seen[name] = true
	defer delete(seen, name)
	disk, ok := disks[name]
	if !ok {
		return "", fmt.Errorf("%w: %s storage disk %q is not defined", glide.ErrInvalidConfig, role, name)
	}
	var scope string
	switch d := disk.(type) {
	case config.LocalDisk:
		absRoot := resolveLocalDiskRoot(d.Root, basePath)
		scope = hashDiskScope(fmt.Sprintf("laravel-local:%s\x00%s", name, absRoot))
	case config.S3Disk:
		scope = hashDiskScope(fmt.Sprintf("laravel-s3:%s\x00%s\x00%s\x00%s", name, d.Region, d.Endpoint, d.Bucket))
	case config.CloudDisk:
		scope = hashDiskScope(fmt.Sprintf("laravel-cloud:%s\x00%s\x00%s\x00%s", name, d.Region, d.Endpoint, d.Bucket))
	case config.ReadThroughDisk:
		if d.Promotion != config.PromoteNever {
			return "", fmt.Errorf("%w: %s disk %q uses ReadThroughDisk with promotion enabled; set Promotion: config.PromoteNever so byte limits are enforced before reading fallback objects", glide.ErrInvalidConfig, role, name)
		}
		pScope, err := inspectDiskChain(role, d.Primary, basePath, disks, seen, memo)
		if err != nil {
			return "", err
		}
		fScope, err := inspectDiskChain(role, d.Fallback, basePath, disks, seen, memo)
		if err != nil {
			return "", err
		}
		scope = hashDiskScope(fmt.Sprintf("laravel-rt:%s\x00%s\x00%s", name, pScope, fScope))
	default:
		scope = hashDiskScope(fmt.Sprintf("laravel-disk:%s\x00%T", name, disk))
	}
	memo[name] = scope
	return scope, nil
}

type service struct {
	config        Config
	registeredCfg *config.Config
	signer        glide.Signer
	urls          *glide.URLBuilder
	coordinator   *glide.RenderCoordinator
	srcDiskName   string
	srcScopeID    string
	cacheDiskName string
	cacheScopeID  string
	wmDiskName    string
	wmScopeID     string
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

// ServerFrom constructs a *glide.Server wired to the application's validated
// Laravel storage disks and shared RenderCoordinator from ctx.
func ServerFrom(ctx context.Context) (*glide.Server, error) {
	svc := laravel.ServicesOf[*service](ctx)
	cfg := svc.config

	srcScopeID := svc.srcScopeID
	cacheScopeID := svc.cacheScopeID
	wmScopeID := svc.wmScopeID

	// Reuse the validated scopes from Package.Register when the active config is unchanged;
	// only re-validate (with memoization) if a different *config.Config is attached to ctx.
	if appCfg := config.From(ctx); appCfg != nil && appCfg != svc.registeredCfg {
		memo := make(map[string]string, len(appCfg.Filesystems.Disks))
		var err error
		if _, srcScopeID, err = validateDiskConfig("source", cfg.SourceDisk, appCfg.Filesystems, appCfg.App.BasePath, memo); err != nil {
			return nil, err
		}
		if _, cacheScopeID, err = validateDiskConfig("cache", cfg.CacheDisk, appCfg.Filesystems, appCfg.App.BasePath, memo); err != nil {
			return nil, err
		}
		if cfg.WatermarksDisk != "" {
			if _, wmScopeID, err = validateDiskConfig("watermarks", cfg.WatermarksDisk, appCfg.Filesystems, appCfg.App.BasePath, memo); err != nil {
				return nil, err
			}
		}
	}

	srcDisk := resolveDisk(ctx, cfg.SourceDisk)
	if srcDisk == nil {
		return nil, fmt.Errorf("%w: source storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.SourceDisk)
	}
	cacheDisk := resolveDisk(ctx, cfg.CacheDisk)
	if cacheDisk == nil {
		return nil, fmt.Errorf("%w: cache storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.CacheDisk)
	}

	srcFS, err := NewStorageFilesystem(srcDisk, srcScopeID)
	if err != nil {
		return nil, err
	}
	cacheFS, err := NewStorageFilesystem(cacheDisk, cacheScopeID)
	if err != nil {
		return nil, err
	}

	var wmFS glide.Filesystem
	if cfg.WatermarksDisk != "" {
		wmDisk := resolveDisk(ctx, cfg.WatermarksDisk)
		if wmDisk == nil {
			return nil, fmt.Errorf("%w: watermarks storage disk %q is unavailable", glide.ErrInvalidConfig, cfg.WatermarksDisk)
		}
		wmFS, err = NewStorageFilesystem(wmDisk, wmScopeID)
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
		CacheNamespace:          cfg.CacheNamespace,
		Watermarks:              wmFS,
		WatermarksPathPrefix:    cfg.WatermarksPathPrefix,
		BaseURL:                 baseURLPath,
		Defaults:                cfg.Defaults,
		Presets:                 cfg.Presets,
		GroupCacheInFolders:     glide.Bool(cfg.GroupCacheInFolders),
		CacheWithFileExtensions: cfg.CacheWithFileExtensions,
		MaxImageSize:            cfg.MaxImageSize,
		Limits:                  cfg.Limits,
		Coordinator:             svc.coordinator,
		Signer:                  svc.signer,
		RequireSignature:        cfg.RequireSignature,
	})
}

// DirectResponse generates (or loads from cache) an image for TRUSTED,
// server-generated imagePath and params without verifying an HTTP signature.
// Never pass untrusted request paths or query parameters to DirectResponse;
// use Serve or ResponseForRequest for HTTP requests.
func DirectResponse(ctx context.Context, imagePath string, params glide.Params) (*web.Response, error) {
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

// ResponseForRequest is the request-aware controller helper for custom Laravel
// routes. It strictly parses the query string, rejects duplicate keys, verifies
// the URL signature in constant time BEFORE resolving storage disks or decoding,
// handles conditional GET (304 Not Modified), and returns a hardened image response.
func ResponseForRequest(r *web.Request) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	svc := laravel.ServicesOf[*service](r)

	params, err := glide.ParseStrictQuery(r.URL.RawQuery)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}

	// Verify signature FIRST in constant time before any disk or decode work.
	if svc.signer != nil {
		if err := glide.ValidateHTTPRequest(svc.signer, r.URL, params); err != nil {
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

	resp, err := srv.ImageResponseDecoded(r, r.URL.Path, params)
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

// Serve is the Laravel for Go web.Handler mounted on the configured Glide route.
// It delegates to ResponseForRequest so signatures are verified before any work.
func Serve(r *web.Request) *web.Response {
	return ResponseForRequest(r)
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
	if parsed, err := url.Parse(baseURL); err == nil {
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
