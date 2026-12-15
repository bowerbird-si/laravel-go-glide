package glide

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-image"
	"github.com/zeebo/xxh3"
)

// CachePathFunc customizes cache path generation, corresponding to PHP
// Server::setCachePathCallable.
type CachePathFunc func(server *Server, imagePath string, params Params) (string, error)

// ServerConfig configures a Glide Server, corresponding to PHP ServerFactory::create.
type ServerConfig struct {
	// Source is the required source image filesystem.
	Source Filesystem
	// SourcePathPrefix prepends a subdirectory to resolved source paths.
	SourcePathPrefix string
	// Cache is the required manipulated image cache filesystem.
	Cache Filesystem
	// CachePathPrefix prepends a subdirectory to generated cache paths.
	CachePathPrefix string
	// Watermarks is an optional filesystem dedicated to watermark overlays.
	Watermarks Filesystem
	// WatermarksPathPrefix prepends a subdirectory inside the Watermarks filesystem.
	WatermarksPathPrefix string
	// BaseURL is the URL path prefix stripped from incoming image paths.
	BaseURL string
	// Defaults are manipulation parameters applied before presets and request params.
	Defaults Params
	// Presets maps preset names (used via the "p" parameter) to manipulation params.
	Presets map[string]Params
	// GroupCacheInFolders groups cached variants under "<sourcePath>/<hash>".
	// Pointer distinguishes omitted (defaults to true, matching PHP) from explicit false.
	GroupCacheInFolders *bool
	// CacheWithFileExtensions appends ".<ext>" to cache filenames (defaults to false).
	CacheWithFileExtensions bool
	// CachePathFunc overrides default xxh3 cache path generation.
	CachePathFunc CachePathFunc
	// MaxImageSize caps output width*height by scaling proportionally (0 disables).
	MaxImageSize int
	// Limits caps input sizes, output dimensions, pixels, DPR, blur, crop zoom, and watermarks.
	Limits Limits
	// Signer, when set, is enforced by ServeHTTP before any storage or image work.
	Signer Signer
	// RequireSignature causes ServeHTTP to fail closed when Signer is nil.
	RequireSignature bool
	// Now overrides the clock used for Expires response headers (defaults to time.Now).
	Now func() time.Time
}

// Bool returns a pointer to b for ServerConfig boolean fields such as GroupCacheInFolders.
func Bool(b bool) *bool { return &b }

// Response holds a cached image payload and HTTP headers, matching PHP
// League\Glide\Responses\PsrResponseFactory plus ETag and Last-Modified validators.
type Response struct {
	Body         []byte
	ContentType  string
	ContentLen   int64
	CacheControl string
	Expires      string
	ETag         string
	LastModified time.Time
}

// Server resolves source paths, caches manipulated images, and serves HTTP
// image responses, corresponding to PHP League\Glide\Server.
type Server struct {
	source                  Filesystem
	sourcePathPrefix        string
	cache                   Filesystem
	cachePathPrefix         string
	baseURL                 string
	defaults                Params
	presets                 map[string]Params
	groupCacheInFolders     bool
	cacheWithFileExtensions bool
	cachePathFunc           CachePathFunc
	api                     *API
	limits                  Limits
	signer                  Signer
	requireSignature        bool
	now                     func() time.Time
}

// NewServer validates cfg and constructs a configured Server,
// corresponding to PHP League\Glide\ServerFactory::create.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Source == nil {
		return nil, fmt.Errorf("%w: source filesystem must be set", ErrInvalidConfig)
	}
	if cfg.Cache == nil {
		return nil, fmt.Errorf("%w: cache filesystem must be set", ErrInvalidConfig)
	}
	if cfg.MaxImageSize < 0 {
		return nil, fmt.Errorf("%w: max_image_size must not be negative", ErrInvalidConfig)
	}
	if cfg.RequireSignature && cfg.Signer == nil {
		return nil, fmt.Errorf("%w: RequireSignature is true but Signer is nil", ErrInvalidConfig)
	}

	limits := cfg.Limits.normalize()
	if err := limits.Validate(); err != nil {
		return nil, err
	}

	srcPrefix, err := CleanPrefix(cfg.SourcePathPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid source_path_prefix: %v", ErrInvalidConfig, err)
	}
	cachePrefix, err := CleanPrefix(cfg.CachePathPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cache_path_prefix: %v", ErrInvalidConfig, err)
	}
	wmPrefix, err := CleanPrefix(cfg.WatermarksPathPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid watermarks_path_prefix: %v", ErrInvalidConfig, err)
	}

	groupFolders := true
	if cfg.GroupCacheInFolders != nil {
		groupFolders = *cfg.GroupCacheInFolders
	}

	presets := make(map[string]Params, len(cfg.Presets))
	for k, v := range cfg.Presets {
		presets[k] = v.Clone()
	}

	manager := image.NewManager(limits.ImageOptions())
	manipulators := DefaultManipulators(cfg.MaxImageSize, cfg.Watermarks, wmPrefix, limits)
	api := NewAPI(manager, manipulators, limits, cfg.MaxImageSize)

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Server{
		source:                  cfg.Source,
		sourcePathPrefix:        srcPrefix,
		cache:                   cfg.Cache,
		cachePathPrefix:         cachePrefix,
		baseURL:                 strings.Trim(cfg.BaseURL, "/"),
		defaults:                cfg.Defaults.Clone(),
		presets:                 presets,
		groupCacheInFolders:     groupFolders,
		cacheWithFileExtensions: cfg.CacheWithFileExtensions,
		cachePathFunc:           cfg.CachePathFunc,
		api:                     api,
		limits:                  limits,
		signer:                  cfg.Signer,
		requireSignature:        cfg.RequireSignature,
		now:                     nowFn,
	}, nil
}

// Source returns the source filesystem (PHP Server::getSource).
func (s *Server) Source() Filesystem { return s.source }

// Cache returns the cache filesystem (PHP Server::getCache).
func (s *Server) Cache() Filesystem { return s.cache }

// API returns the manipulation API (PHP Server::getApi).
func (s *Server) API() *API { return s.api }

// BaseURL returns the normalized base URL prefix (PHP Server::getBaseUrl).
func (s *Server) BaseURL() string { return s.baseURL }

// SourcePathPrefix returns the normalized source path prefix (PHP Server::getSourcePathPrefix).
func (s *Server) SourcePathPrefix() string { return s.sourcePathPrefix }

// CachePathPrefix returns the normalized cache path prefix (PHP Server::getCachePathPrefix).
func (s *Server) CachePathPrefix() string { return s.cachePathPrefix }

// GroupCacheInFolders reports whether cached images are grouped in folders (PHP Server::getGroupCacheInFolders).
func (s *Server) GroupCacheInFolders() bool { return s.groupCacheInFolders }

// CacheWithFileExtensions reports whether cache filenames include extensions (PHP Server::getCacheWithFileExtensions).
func (s *Server) CacheWithFileExtensions() bool { return s.cacheWithFileExtensions }

// Defaults returns a copy of the default manipulation parameters (PHP Server::getDefaults).
func (s *Server) Defaults() Params { return s.defaults.Clone() }

// Presets returns a copy of the configured presets (PHP Server::getPresets).
func (s *Server) Presets() map[string]Params {
	out := make(map[string]Params, len(s.presets))
	for k, v := range s.presets {
		out[k] = v.Clone()
	}
	return out
}

// SourcePath resolves and validates an untrusted image path against BaseURL
// and SourcePathPrefix, corresponding to PHP Server::getSourcePath.
func (s *Server) SourcePath(imagePath string) (string, error) {
	cleaned, err := CleanRequestPath(imagePath, s.baseURL)
	if err != nil {
		return "", err
	}
	if s.sourcePathPrefix != "" {
		return s.sourcePathPrefix + "/" + cleaned, nil
	}
	return cleaned, nil
}

// SourceFileExists reports whether the resolved source file exists,
// corresponding to PHP Server::sourceFileExists.
func (s *Server) SourceFileExists(ctx context.Context, imagePath string) (bool, error) {
	srcPath, err := s.SourcePath(imagePath)
	if err != nil {
		return false, err
	}
	return s.source.FileExists(ctx, srcPath)
}

// AllParams merges defaults, comma-separated presets ("p"), and request params,
// keeping only recognized API parameters, corresponding to PHP Server::getAllParams.
func (s *Server) AllParams(params Params) Params {
	all := s.defaults.Clone()

	if rawPresets, ok := params["p"]; ok && rawPresets != "" {
		for _, name := range strings.Split(rawPresets, ",") {
			if preset, exists := s.presets[name]; exists {
				for k, v := range preset {
					all[k] = v
				}
			}
		}
	}

	for k, v := range params {
		all[k] = v
	}

	allowed := make(map[string]struct{}, len(s.api.apiParams))
	for _, k := range s.api.apiParams {
		allowed[k] = struct{}{}
	}

	filtered := make(Params, len(all))
	for k, v := range all {
		if _, ok := allowed[k]; ok {
			filtered[k] = v
		}
	}
	return filtered
}

// CachePath computes the deterministic xxh3 cache path for imagePath and params,
// corresponding to PHP Server::getCachePath.
func (s *Server) CachePath(imagePath string, params Params) (string, error) {
	if s.cachePathFunc != nil {
		custom, err := s.cachePathFunc(s, imagePath, params)
		if err != nil {
			return "", err
		}
		return CleanRelativePath(custom)
	}

	srcPath, err := s.SourcePath(imagePath)
	if err != nil {
		return "", err
	}

	unprefixed := srcPath
	if s.sourcePathPrefix != "" {
		unprefixed = strings.TrimPrefix(srcPath, s.sourcePathPrefix+"/")
	}

	all := s.AllParams(params)
	delete(all, "s")
	delete(all, "p")

	digest := fmt.Sprintf("%016x", xxh3.HashString(unprefixed+"?"+PHPBuildQuery(all)))
	cachedPath := digest

	if s.groupCacheInFolders {
		cachedPath = unprefixed + "/" + cachedPath
	}

	if s.cachePathPrefix != "" {
		cachedPath = s.cachePathPrefix + "/" + cachedPath
	}

	if s.cacheWithFileExtensions {
		ext := all["fm"]
		if ext == "" {
			ext = strings.TrimPrefix(path.Ext(unprefixed), ".")
		}
		if strings.EqualFold(ext, "pjpg") {
			ext = "jpg"
		}
		if ext != "" {
			// Ensure extension cannot inject path separators or traversal.
			if strings.ContainsAny(ext, "/\\.") || hasForbiddenPathChars(ext) {
				return "", fmt.Errorf("%w: invalid cache extension %q", ErrInvalidPath, ext)
			}
			cachedPath += "." + strings.ToLower(ext)
		}
	}

	return CleanRelativePath(cachedPath)
}

// CacheFileExists reports whether the manipulated variant is already cached,
// corresponding to PHP Server::cacheFileExists.
func (s *Server) CacheFileExists(ctx context.Context, imagePath string, params Params) (bool, error) {
	cachePath, err := s.CachePath(imagePath, params)
	if err != nil {
		return false, err
	}
	return s.cache.FileExists(ctx, cachePath)
}

// DeleteCache removes all cached variants for imagePath when GroupCacheInFolders
// is enabled, corresponding to PHP Server::deleteCache.
func (s *Server) DeleteCache(ctx context.Context, imagePath string) error {
	if !s.groupCacheInFolders {
		return fmt.Errorf("%w: deleting cached image manipulations requires GroupCacheInFolders", ErrInvalidConfig)
	}
	cachePath, err := s.CachePath(imagePath, nil)
	if err != nil {
		return err
	}
	dir := path.Dir(cachePath)
	if dir == "." || dir == "" {
		return fmt.Errorf("%w: cannot determine cache folder", ErrInvalidPath)
	}
	return s.cache.DeleteDirectory(ctx, dir)
}

// MakeImage generates the manipulated image into the cache if not already present
// and returns the cache path, corresponding to PHP Server::makeImage.
func (s *Server) MakeImage(ctx context.Context, imagePath string, params Params) (string, error) {
	srcPath, err := s.SourcePath(imagePath)
	if err != nil {
		return "", err
	}
	allParams := s.AllParams(params)
	if err := s.api.ValidateParams(allParams); err != nil {
		return "", err
	}
	cachePath, err := s.CachePath(imagePath, params)
	if err != nil {
		return "", err
	}

	exists, err := s.cache.FileExists(ctx, cachePath)
	if err == nil && exists {
		return cachePath, nil
	}

	srcExists, err := s.source.FileExists(ctx, srcPath)
	if err != nil {
		return "", fmt.Errorf("%w: check source: %v", ErrFilesystem, err)
	}
	if !srcExists {
		return "", fmt.Errorf("%w: %s", ErrFileNotFound, srcPath)
	}

	sourceBytes, err := s.source.Read(ctx, srcPath, s.limits.MaxInputBytes)
	if err != nil {
		return "", err
	}

	encoded, err := s.api.Run(ctx, sourceBytes, allParams)
	if err != nil {
		return "", err
	}

	if err := s.cache.Write(ctx, cachePath, encoded.Bytes()); err != nil {
		return "", fmt.Errorf("%w: write cache: %v", ErrFilesystem, err)
	}

	return cachePath, nil
}

// ImageAsBase64 generates (or loads from cache) the image and returns a data URI,
// corresponding to PHP Server::getImageAsBase64.
func (s *Server) ImageAsBase64(ctx context.Context, imagePath string, params Params) (string, error) {
	cachePath, err := s.MakeImage(ctx, imagePath, params)
	if err != nil {
		return "", err
	}
	data, err := s.cache.Read(ctx, cachePath, s.limits.MaxInputBytes)
	if err != nil {
		return "", err
	}
	meta, err := s.cache.Stat(ctx, cachePath)
	if err != nil {
		return "", err
	}
	return "data:" + meta.MimeType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// ImageResponse generates (or loads from cache) the image along with HTTP
// response headers (Content-Type, Content-Length, Cache-Control, Expires,
// ETag, Last-Modified), corresponding to PHP Server::getImageResponse.
func (s *Server) ImageResponse(ctx context.Context, imagePath string, params Params) (*Response, error) {
	cachePath, err := s.MakeImage(ctx, imagePath, params)
	if err != nil {
		return nil, err
	}
	data, err := s.cache.Read(ctx, cachePath, s.limits.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	meta, err := s.cache.Stat(ctx, cachePath)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	expires := s.now().UTC().AddDate(1, 0, 0).Format(http.TimeFormat)

	return &Response{
		Body:         data,
		ContentType:  meta.MimeType,
		ContentLen:   int64(len(data)),
		CacheControl: "max-age=31536000, public",
		Expires:      expires,
		ETag:         etag,
		LastModified: meta.LastModified.UTC().Truncate(time.Second),
	}, nil
}

// ServeHTTP serves GET/HEAD image requests. When a Signer is configured (or
// RequireSignature is set), signature verification runs in constant time BEFORE
// any path resolution, storage read, or image decoding.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	// Reject duplicate query parameter keys (prevents HTTP parameter pollution).
	query := r.URL.Query()
	for _, vals := range query {
		if len(vals) > 1 {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
	}
	params := ParamsFromQuery(query)

	// Verify signature FIRST, before any filesystem or decoding work.
	if s.signer != nil {
		if err := s.signer.ValidateRequest(r.URL.Path, params); err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
	} else if s.requireSignature {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	// Reject encoded path separators or backslashes in raw URL paths.
	if r.URL.RawPath != "" {
		lowerRaw := strings.ToLower(r.URL.RawPath)
		if strings.Contains(lowerRaw, "%2f") || strings.Contains(lowerRaw, "%5c") {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
	}

	resp, err := s.ImageResponse(r.Context(), r.URL.Path, params)
	if err != nil {
		status := HTTPStatusForError(err)
		http.Error(w, http.StatusText(status), status)
		return
	}

	w.Header().Set("Content-Type", resp.ContentType)
	w.Header().Set("Cache-Control", resp.CacheControl)
	w.Header().Set("Expires", resp.Expires)
	w.Header().Set("ETag", resp.ETag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !resp.LastModified.IsZero() {
		w.Header().Set("Last-Modified", resp.LastModified.Format(http.TimeFormat))
	}

	if checkConditionalNotModified(r, resp.ETag, resp.LastModified) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.Header().Set("Content-Length", strconv.FormatInt(resp.ContentLen, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(resp.Body)
	}
}

// HTTPStatusForError maps Glide sentinel errors to safe HTTP status codes
// without exposing internal filesystem paths.
func HTTPStatusForError(err error) int {
	switch {
	case errors.Is(err, ErrSignatureMissing), errors.Is(err, ErrSignatureInvalid):
		return http.StatusForbidden
	case errors.Is(err, ErrFileNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrInvalidPath), errors.Is(err, ErrInvalidFormat), errors.Is(err, ErrLimitExceeded):
		return http.StatusBadRequest
	case errors.Is(err, ErrUnsupportedFormat):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, image.ErrLimitExceeded), errors.Is(err, image.ErrInvalidGeometry), errors.Is(err, image.ErrSVG):
		return http.StatusBadRequest
	case errors.Is(err, image.ErrUnsupportedInput), errors.Is(err, image.ErrUnsupported):
		return http.StatusUnsupportedMediaType
	default:
		return http.StatusInternalServerError
	}
}

func checkConditionalNotModified(r *http.Request, etag string, lastMod time.Time) bool {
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
