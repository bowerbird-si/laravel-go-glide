package glide

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-image"
	"github.com/zeebo/xxh3"
)

// CachePathFunc customizes cache path generation, corresponding to PHP
// Server::setCachePathCallable. Returned paths are validated and confined
// within the server's cache namespace.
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
	// CacheNamespace sets an explicit isolation namespace under CachePathPrefix.
	// Required when Source or Watermarks does not implement ScopedFilesystem
	// unless UnscopedCachePath is explicitly enabled.
	CacheNamespace string
	// UnscopedCachePath disables automatic source/watermark cache namespacing so
	// cache paths match PHP league/glide 4.x's raw "<sourcePath>/<xxh3>" layout.
	// Only enable when the cache filesystem is dedicated to a single source and
	// watermark security domain.
	UnscopedCachePath bool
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
	// CacheWithFileExtensions appends a safe raster ".<ext>" suffix to cache filenames (defaults to false).
	CacheWithFileExtensions bool
	// CachePathFunc overrides default xxh3 cache path generation (confined to the server's cache namespace).
	CachePathFunc CachePathFunc
	// MaxImageSize caps output width*height (including expanded borders) when positive (0 disables).
	MaxImageSize int
	// Limits caps input/output bytes, dimensions, pixels, DPR, blur, crop zoom, watermarks, and concurrency.
	Limits Limits
	// Coordinator optionally shares singleflight coalescing and concurrency caps across Server instances.
	Coordinator *RenderCoordinator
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
	cacheScope              string
	baseURL                 string
	defaults                Params
	presets                 map[string]Params
	groupCacheInFolders     bool
	cacheWithFileExtensions bool
	cachePathFunc           CachePathFunc
	api                     *API
	limits                  Limits
	coordinator             *RenderCoordinator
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
	cacheNS, err := CleanPrefix(cfg.CacheNamespace)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cache_namespace: %v", ErrInvalidConfig, err)
	}
	wmPrefix, err := CleanPrefix(cfg.WatermarksPathPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid watermarks_path_prefix: %v", ErrInvalidConfig, err)
	}

	cacheScope, err := deriveCacheScope(cfg.Source, srcPrefix, cfg.Watermarks, wmPrefix, cacheNS, cfg.MaxImageSize, cfg.UnscopedCachePath)
	if err != nil {
		return nil, err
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

	coord := cfg.Coordinator
	if coord == nil {
		coord = NewRenderCoordinator(limits.MaxConcurrentRenders)
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Server{
		source:                  cfg.Source,
		sourcePathPrefix:        srcPrefix,
		cache:                   cfg.Cache,
		cachePathPrefix:         cachePrefix,
		cacheScope:              cacheScope,
		baseURL:                 normalizeBaseURL(cfg.BaseURL),
		defaults:                cfg.Defaults.Clone(),
		presets:                 presets,
		groupCacheInFolders:     groupFolders,
		cacheWithFileExtensions: cfg.CacheWithFileExtensions,
		cachePathFunc:           cfg.CachePathFunc,
		api:                     api,
		limits:                  limits,
		coordinator:             coord,
		signer:                  cfg.Signer,
		requireSignature:        cfg.RequireSignature,
		now:                     nowFn,
	}, nil
}

func deriveCacheScope(src Filesystem, srcPrefix string, wm Filesystem, wmPrefix, explicitNS string, maxImageSize int, unscoped bool) (string, error) {
	if unscoped {
		return "", nil
	}
	var srcID string
	if scoped, ok := src.(ScopedFilesystem); ok && scoped.ScopeID() != "" {
		srcID = scoped.ScopeID()
	} else if explicitNS == "" {
		return "", fmt.Errorf("%w: opaque source filesystem requires CacheNamespace (or opt-in UnscopedCachePath)", ErrInvalidConfig)
	}

	var wmID string
	if wm != nil {
		if scoped, ok := wm.(ScopedFilesystem); ok && scoped.ScopeID() != "" {
			wmID = scoped.ScopeID()
		} else if explicitNS == "" {
			return "", fmt.Errorf("%w: opaque watermarks filesystem requires CacheNamespace (or opt-in UnscopedCachePath)", ErrInvalidConfig)
		}
	}

	h := sha256.New()
	_, _ = fmt.Fprintf(h, "ns=%s\x00src=%s\x00sp=%s\x00wm=%s\x00wp=%s\x00max=%d", explicitNS, srcID, srcPrefix, wmID, wmPrefix, maxImageSize)
	digest := hex.EncodeToString(h.Sum(nil))[:16]
	if explicitNS != "" {
		return explicitNS + "/" + digest, nil
	}
	return digest, nil
}

func normalizeBaseURL(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "http:" + raw
	}
	if parsed, err := url.Parse(raw); err == nil {
		return strings.Trim(parsed.Path, "/")
	}
	return strings.Trim(raw, "/")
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

func (s *Server) cacheNamespaceRoot() string {
	switch {
	case s.cachePathPrefix != "" && s.cacheScope != "":
		return s.cachePathPrefix + "/" + s.cacheScope
	case s.cachePathPrefix != "":
		return s.cachePathPrefix
	case s.cacheScope != "":
		return s.cacheScope
	default:
		return ""
	}
}

func (s *Server) applySourcePrefix(unprefixed string) string {
	if s.sourcePathPrefix != "" {
		return s.sourcePathPrefix + "/" + unprefixed
	}
	return unprefixed
}

// SourcePath resolves and validates a raw (possibly percent-encoded) image path
// against BaseURL and SourcePathPrefix, corresponding to PHP Server::getSourcePath.
func (s *Server) SourcePath(imagePath string) (string, error) {
	cleaned, err := CleanRequestPath(imagePath, s.baseURL)
	if err != nil {
		return "", err
	}
	return s.applySourcePrefix(cleaned), nil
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

func (s *Server) cachePathForClean(unprefixed string, rawPath string, params Params) (string, error) {
	nsRoot := s.cacheNamespaceRoot()

	if s.cachePathFunc != nil {
		custom, err := s.cachePathFunc(s, rawPath, params)
		if err != nil {
			return "", err
		}
		cleanCustom, err := CleanRelativePath(custom)
		if err != nil {
			return "", err
		}
		if nsRoot != "" {
			// Confine custom cache paths inside the server's assigned namespace.
			if cleanCustom != nsRoot && !strings.HasPrefix(cleanCustom, nsRoot+"/") {
				cleanCustom = nsRoot + "/" + cleanCustom
			}
		}
		return CleanRelativePath(cleanCustom)
	}

	all := s.AllParams(params)
	delete(all, "s")
	delete(all, "p")

	digest := fmt.Sprintf("%016x", xxh3.HashString(unprefixed+"?"+PHPBuildQuery(all)))
	cachedPath := digest

	if s.groupCacheInFolders {
		cachedPath = unprefixed + "/" + cachedPath
	}

	if nsRoot != "" {
		cachedPath = nsRoot + "/" + cachedPath
	}

	if s.cacheWithFileExtensions {
		ext := safeCacheExtension(all["fm"], unprefixed)
		cachedPath += "." + ext
	}

	return CleanRelativePath(cachedPath)
}

// safeCacheExtension restricts cache filename suffixes strictly to known raster
// image extensions (matching Glide's Encoder fallback to "jpg").
func safeCacheExtension(fm string, sourcePath string) string {
	candidate := strings.ToLower(strings.TrimSpace(fm))
	if candidate == "" {
		candidate = strings.ToLower(strings.TrimPrefix(path.Ext(sourcePath), "."))
	}
	switch candidate {
	case "jpg", "jpeg", "pjpg":
		return "jpg"
	case "png":
		return "png"
	case "gif":
		return "gif"
	case "webp":
		return "webp"
	case "tiff", "tif":
		return "tiff"
	default:
		return "jpg"
	}
}

// CachePath computes the deterministic xxh3 cache path for imagePath and params,
// corresponding to PHP Server::getCachePath.
func (s *Server) CachePath(imagePath string, params Params) (string, error) {
	if s.cachePathFunc != nil {
		return s.cachePathForClean("", imagePath, params)
	}
	unprefixed, err := CleanRequestPath(imagePath, s.baseURL)
	if err != nil {
		return "", err
	}
	return s.cachePathForClean(unprefixed, imagePath, params)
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
// is enabled, corresponding to PHP Server::deleteCache. Deletion is strictly
// confined beneath the server's cache namespace.
func (s *Server) DeleteCache(ctx context.Context, imagePath string) error {
	if !s.groupCacheInFolders {
		return fmt.Errorf("%w: deleting cached image manipulations requires GroupCacheInFolders", ErrInvalidConfig)
	}
	cachePath, err := s.CachePath(imagePath, nil)
	if err != nil {
		return err
	}
	dir := path.Dir(cachePath)
	nsRoot := s.cacheNamespaceRoot()
	if dir == "." || dir == "" || dir == nsRoot {
		return fmt.Errorf("%w: refusing to delete cache namespace root", ErrInvalidPath)
	}
	if nsRoot != "" && !strings.HasPrefix(dir, nsRoot+"/") {
		return fmt.Errorf("%w: cache folder %q outside server namespace", ErrInvalidPath, dir)
	}
	return s.cache.DeleteDirectory(ctx, dir)
}

func (s *Server) makeImageResolved(ctx context.Context, unprefixed string, rawPath string, params Params) (string, error) {
	srcPath := s.applySourcePrefix(unprefixed)
	allParams := s.AllParams(params)
	if err := s.api.ValidateParams(allParams); err != nil {
		return "", err
	}
	cachePath, err := s.cachePathForClean(unprefixed, rawPath, params)
	if err != nil {
		return "", err
	}

	if exists, err := s.cache.FileExists(ctx, cachePath); err == nil && exists {
		return cachePath, nil
	}

	return s.coordinator.Do(ctx, cachePath, func() (string, error) {
		// Re-check cache after waiting on singleflight/semaphore.
		if exists, err := s.cache.FileExists(ctx, cachePath); err == nil && exists {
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

		outBytes := encoded.Bytes()
		if int64(len(outBytes)) > s.limits.MaxOutputBytes {
			return "", fmt.Errorf("%w: encoded output size %d exceeds max %d", ErrLimitExceeded, len(outBytes), s.limits.MaxOutputBytes)
		}

		if err := s.cache.Write(ctx, cachePath, outBytes); err != nil {
			return "", fmt.Errorf("%w: write cache: %v", ErrFilesystem, err)
		}

		return cachePath, nil
	})
}

// MakeImage generates the manipulated image into the cache if not already present
// and returns the cache path, corresponding to PHP Server::makeImage.
func (s *Server) MakeImage(ctx context.Context, imagePath string, params Params) (string, error) {
	unprefixed, err := CleanRequestPath(imagePath, s.baseURL)
	if err != nil {
		return "", err
	}
	return s.makeImageResolved(ctx, unprefixed, imagePath, params)
}

func (s *Server) readCachedResponse(ctx context.Context, cachePath string) (*Response, error) {
	data, err := s.cache.Read(ctx, cachePath, s.limits.MaxOutputBytes)
	if err != nil {
		return nil, err
	}
	mime, ok := DetectSafeRasterMIME(data)
	if !ok {
		return nil, fmt.Errorf("%w: cached payload is not a supported raster image", ErrUnsupportedFormat)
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
		ContentType:  mime,
		ContentLen:   int64(len(data)),
		CacheControl: "max-age=31536000, public",
		Expires:      expires,
		ETag:         etag,
		LastModified: meta.LastModified.UTC().Truncate(time.Second),
	}, nil
}

// ImageAsBase64 generates (or loads from cache) the image and returns a data URI,
// corresponding to PHP Server::getImageAsBase64.
func (s *Server) ImageAsBase64(ctx context.Context, imagePath string, params Params) (string, error) {
	resp, err := s.ImageResponse(ctx, imagePath, params)
	if err != nil {
		return "", err
	}
	return "data:" + resp.ContentType + ";base64," + base64.StdEncoding.EncodeToString(resp.Body), nil
}

// ImageResponse generates (or loads from cache) the image along with HTTP
// response headers (Content-Type, Content-Length, Cache-Control, Expires,
// ETag, Last-Modified), corresponding to PHP Server::getImageResponse.
// imagePath is percent-decoded once (matching PHP Server::getSourcePath).
func (s *Server) ImageResponse(ctx context.Context, imagePath string, params Params) (*Response, error) {
	cachePath, err := s.MakeImage(ctx, imagePath, params)
	if err != nil {
		return nil, err
	}
	return s.readCachedResponse(ctx, cachePath)
}

// ImageResponseDecoded behaves like ImageResponse for an already percent-decoded
// HTTP request path (such as Go's r.URL.Path) so literal characters like "%" and
// "#" are not double-decoded.
func (s *Server) ImageResponseDecoded(ctx context.Context, decodedPath string, params Params) (*Response, error) {
	unprefixed, err := CleanDecodedRequestPath(decodedPath, s.baseURL)
	if err != nil {
		return nil, err
	}
	cachePath, err := s.makeImageResolved(ctx, unprefixed, decodedPath, params)
	if err != nil {
		return nil, err
	}
	return s.readCachedResponse(ctx, cachePath)
}

// ParseStrictQuery strictly parses rawQuery with url.ParseQuery and rejects
// malformed query strings or duplicate parameter keys (HTTP Parameter Pollution).
func ParseStrictQuery(rawQuery string) (Params, error) {
	if rawQuery == "" {
		return Params{}, nil
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed query string", ErrInvalidPath)
	}
	for _, vals := range values {
		if len(vals) > 1 {
			return nil, fmt.Errorf("%w: duplicate query parameter", ErrInvalidPath)
		}
	}
	return ParamsFromQuery(values), nil
}

// ValidateHTTPRequest verifies an incoming HTTP request URL against signer in
// constant time. Default HMAC-SHA256 signers validate strictly against the
// canonical decoded reqURL.Path. Opt-in legacy MD5 signers
// (AlgorithmGlideCompat) accept either reqURL.Path or the RFC-3986-escaped
// reqURL.EscapedPath() so existing PHP league/glide 4.x URLs containing spaces
// or percent-encoded characters continue to verify.
func ValidateHTTPRequest(signer Signer, reqURL *url.URL, params Params) error {
	if signer == nil || reqURL == nil {
		return fmt.Errorf("%w: signer is not configured", ErrInvalidConfig)
	}
	err := signer.ValidateRequest(reqURL.Path, params)
	if err == nil {
		return nil
	}
	if sig, ok := signer.(*Signature); ok && sig.Algorithm() == AlgorithmGlideCompat {
		escaped := reqURL.EscapedPath()
		if escaped != reqURL.Path {
			if errEsc := sig.ValidateRequest(escaped, params); errEsc == nil {
				return nil
			}
		}
	}
	return err
}

// ServeHTTP serves GET/HEAD image requests. Query parsing, duplicate-key checks,
// and constant-time signature verification run BEFORE any path resolution,
// storage access, or image decoding.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	params, err := ParseStrictQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	// Verify signature FIRST, before any filesystem or decoding work.
	if s.signer != nil {
		if err := ValidateHTTPRequest(s.signer, r.URL, params); err != nil {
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

	resp, err := s.ImageResponseDecoded(r.Context(), r.URL.Path, params)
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
