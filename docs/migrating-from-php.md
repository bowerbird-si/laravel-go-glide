# Migrating from PHP

Map `league/glide` 4.2.1 classes, options and query parameters to `laravel-go-glide`, and review every deliberate difference from PHP.

## API mapping

| PHP (`league/glide` 4.2.1) | Go (`laravel-go-glide`) |
| --- | --- |
| `ServerFactory::create($config)` | `glide.NewServer(glide.ServerConfig{...})` |
| `Server::getSourcePath($path)` | `srv.SourcePath(path)` |
| `Server::getCachePath($path, $params)` | `srv.CachePath(path, params)` |
| `Server::getAllParams($params)` | `srv.AllParams(params)` |
| `Server::makeImage($path, $params)` | `srv.MakeImage(ctx, path, params)` |
| `Server::getImageAsBase64($path, $params)` | `srv.ImageAsBase64(ctx, path, params)` |
| `Server::getImageResponse($path, $params)` | `srv.ImageResponse(ctx, path, params)` |
| `Server::outputImage($path, $params)` | `srv.ServeHTTP(w, r)` or `laravelglide.Serve(r)` |
| `Server::sourceFileExists($path)` | `srv.SourceFileExists(ctx, path)` |
| `Server::cacheFileExists($path, $params)` | `srv.CacheFileExists(ctx, path, params)` |
| `Server::deleteCache($path)` | `srv.DeleteCache(ctx, path)` |
| `SignatureFactory::create($key)` | `glide.SignatureFactoryCreate(key)` (HMAC-SHA256) or `glide.NewLegacyMD5Signature(key)` |
| `Signature::addSignature($path, $params)` | `sig.AddSignature(path, params)` |
| `Signature::validateRequest($path, $params)` | `sig.ValidateRequest(path, params)` |
| `UrlBuilderFactory::create($base, $key)` | `glide.URLBuilderFactoryCreate(base, key)` |
| `UrlBuilder::getUrl($path, $params)` | `builder.GetURL(path, params)` |
| `Manipulators\Helpers\Color` | `glide.ParseColor(value)` |
| `Manipulators\Helpers\Dimension` | `glide.ParseDimension(w, h, dpr, value)` |
| `Api\Encoder::supportedFormats()` | `glide.SupportedFormats()` |

## Before and after

PHP:

```php
$server = League\Glide\ServerFactory::create([
    'source' => '/var/app/source',
    'cache' => '/var/app/cache',
    'base_url' => 'img',
    'max_image_size' => 2000 * 2000,
    'presets' => ['small' => ['w' => 200, 'h' => 200, 'fit' => 'crop']],
]);

League\Glide\Signatures\SignatureFactory::create($signKey)
    ->validateRequest($path, $_GET);

$response = $server->getImageResponse($path, $_GET);
```

Go:

```go
srcFS, err := glide.NewLocalFilesystem("/var/app/source")
cacheFS, err := glide.NewLocalFilesystem("/var/app/cache")
signer, err := glide.NewSignature(signKey)

srv, err := glide.NewServer(glide.ServerConfig{
	Source:           srcFS,
	Cache:            cacheFS,
	BaseURL:          "img",
	MaxImageSize:     2000 * 2000,
	Presets:          map[string]glide.Params{"small": {"w": "200", "h": "200", "fit": "crop"}},
	Signer:           signer,
	RequireSignature: true,
})
// Mount srv as an http.Handler; ServeHTTP validates signatures first.
```

## Deliberate differences from PHP

Every `diverged` row in [`parity.toml`](../parity.toml) is listed here:

1. **Default URL signatures (`signature.hmac`):** `NewSignature`, `SignatureFactoryCreate` and `URLBuilderFactoryCreate` sign URLs with HMAC-SHA256 and verify signatures in constant time. If you must validate existing URLs signed by PHP `league/glide` 4.x, opt in with `glide.NewLegacyMD5Signature(key)` or `GLIDE_SIGNATURE_ALGORITHM=md5-compat` (which also verifies in constant time).
2. **Unsupported output codecs (`api.encoder.unsupported-formats`):** Built on pure-Go `laravel-go-image`, which encodes JPEG, PNG, GIF, WebP and TIFF. `fm=avif`, `fm=heic` and `fm=jxl` return `glide.ErrUnsupportedFormat` (`415 Unsupported Media Type` over HTTP).
3. **Progressive JPEG and interlacing (`api.encoder.progressive-interlace`):** `fm=pjpg` writes standard baseline `image/jpeg` (and uses `.jpg` when `CacheWithFileExtensions` is enabled), and `interlace` does not switch PNG/GIF/JPEG to interlaced/progressive output.
4. **JPEG shrink-on-load (`api.decoder.shrink-on-load`):** Decoding runs in pure Go through `laravel-go-image` with strict pre-decode dimension, pixel, frame and byte-size limits rather than native `libjpeg`/`Imagick` shrink-on-load FFI.
5. **EXIF temp directory (`server.temp-dir`):** EXIF orientation parsing runs directly in memory in `laravel-go-image`, so `temp_dir` is not needed.
6. **Factory extension points and Laravel adapter (`server.factory`):** PHP's `ServerFactory` accepts custom `encoder`, `decoder`, `response` factory and driver options, and PHP's Laravel response integration is published separately from `league/glide`. Go provides typed `NewServer(ServerConfig)`, `glide.Response`, `net/http.Handler` and the bundled `laravelglide` adapter directly; custom manipulators remain configurable via `glide.NewAPI`.

## Migration traps

- **Query key order and wire interoperability:** `URLBuilder.GetURL` emits query parameters in deterministic sorted key order and escapes each path segment with `url.PathEscape`. Cross-language verification against existing PHP `league/glide` 4.x URLs applies when using opt-in legacy MD5 mode (`NewLegacyMD5Signature` / `GLIDE_SIGNATURE_ALGORITHM=md5-compat`), which verifies both decoded paths and RFC-3986-escaped paths (such as `photo%20example.png`).
- **Default cache isolation:** By default, `NewServer` prefixes cache paths with a source/watermark isolation scope so two servers sharing a cache disk never serve another source's image. Opt in to `UnscopedCachePath: true` only when migrating a single-tenant cache that must match PHP's raw `<sourcePath>/<xxh3>` layout.
- **Strict path validation:** Request paths containing `..`, `.`, backslashes, NUL bytes, drive prefixes or schemes (`file://`) are rejected with `glide.ErrInvalidPath`.
- **Pixel-level codec differences:** Resampling, blur, sharpen, contrast, sepia, gamma and lossy JPEG/WebP output can differ slightly at the pixel level from PHP GD (`libgd`) while preserving dimensions, MIME types and visual output. All 153 PHP fixtures verify against explicit documented tolerances in [`conformance_test.go`](../conformance_test.go).
