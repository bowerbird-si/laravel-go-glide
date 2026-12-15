# Troubleshooting

Diagnose common sentinel errors, HTTP status codes, signing mismatches, path rejections and codec limits in `laravel-go-glide`.

## HTTP status codes and sentinel errors

| Sentinel error | HTTP status | Typical cause and fix |
| --- | --- | --- |
| `glide.ErrSignatureMissing` | `403 Forbidden` | Request omitted `s`, or `RequireSignature` is `true` while `SignKey` is empty. Set `GLIDE_SIGN_KEY` and generate URLs with `URLBuilder.GetURL` or `laravelglide.URL`. |
| `glide.ErrSignatureInvalid` | `403 Forbidden` | Query parameters or path were altered after signing, or the wrong algorithm/key is configured. Verify `BaseURL` matches the served route prefix and `SignatureAlgorithm` matches the signer. |
| `glide.ErrFileNotFound` | `404 Not Found` | Source file does not exist at `<SourcePathPrefix>/<path>`, or the path was empty after stripping `BaseURL`. Check `SourceDisk`, `SourcePathPrefix` and `BaseURL`. |
| `glide.ErrInvalidPath` | `400 Bad Request` | Path contained `..`, `.`, backslashes, NUL bytes, control chars, `://` or encoded `%2f`/`%5c`. Pass clean relative paths such as `photos/cat.jpg`. |
| `glide.ErrInvalidFormat` | `400 Bad Request` | Unknown `fm` value. Use one of `jpg`, `pjpg`, `png`, `gif`, `webp` or `tiff`. |
| `glide.ErrLimitExceeded` | `400 Bad Request` | Source bytes, dimensions, pixel count, `dpr`, crop zoom, border expansion or watermark size exceeded `Limits`. Increase only what you need or lower requested dimensions. |
| `glide.ErrUnsupportedFormat` | `415 Unsupported Media Type` | Requested `fm=avif`, `fm=heic` or `fm=jxl`, which are unavailable in pure-Go `laravel-go-image`. Use `webp`, `jpg` or `png`. |
| `glide.ErrInvalidConfig` | `500 Internal Server Error` | Missing `Source`/`Cache`, invalid prefix/limit, or calling `DeleteCache` when `GroupCacheInFolders` is `false`. |
| `glide.ErrFilesystem` | `500 Internal Server Error` | Storage read/write failure or symlink escape blocked by `os.Root`. Check disk permissions and ensure files inside local roots are regular files, not external symlinks. |

## Frequent issues

### Signed URLs return `403 Forbidden` behind a reverse proxy or prefix

- **Cause:** `URLBuilder` signs the full URL path (for example `/img/photos/cat.jpg`), including the `BaseURL` path prefix. If a proxy strips `/img` before forwarding to Go, `r.URL.Path` is `/photos/cat.jpg` and does not match the signed path.
- **Fix:** Ensure `Config.BaseURL` (or `URLBuilder` base URL path) matches the exact `r.URL.Path` received by `ServeHTTP` / `laravelglide.Serve`.

### Existing PHP `league/glide` signed URLs return `403 Forbidden`

- **Cause:** `laravel-go-glide` defaults to HMAC-SHA256 (`AlgorithmHMACSHA256`), whereas PHP `league/glide` 4.x uses MD5 signatures.
- **Fix:** Opt in to legacy verification with `glide.NewLegacyMD5Signature(key)` or `GLIDE_SIGNATURE_ALGORITHM=md5-compat` while migrating callers to HMAC-SHA256.

### Duplicate query parameters return `400 Bad Request`

- **Cause:** `ServeHTTP` and `laravelglide.Serve` reject repeated query keys such as `?w=100&w=200` to prevent parameter pollution between caches and the origin.
- **Fix:** Ensure URL builders emit each parameter once.

### `DeleteCache` returns `glide.ErrInvalidConfig`

- **Cause:** `GroupCacheInFolders` is `false`, so cached files are stored flat by hash rather than under `<sourcePath>/<hash>`.
- **Fix:** Leave `GroupCacheInFolders` enabled (the default) when per-image cache invalidation is needed.
