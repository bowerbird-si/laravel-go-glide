# Security and limits

Trust boundaries, URL signature enforcement, path confinement and pre-decode resource caps enforced by `laravel-go-glide`.

See [SECURITY.md](../SECURITY.md) for vulnerability reporting and [design/threat-model.md](../design/threat-model.md) for the full threat model.

## What the package enforces

### Constant-time signature check before work

- `Server.ServeHTTP` and `laravelglide.Serve` check for duplicate query parameter keys (`400 Bad Request`) and verify the `s` signature in constant time (`crypto/subtle.ConstantTimeCompare`) **before** resolving paths, checking cache or source storage, or decoding bytes.
- `RequireSignature` defaults to `true` in `laravelglide.DefaultConfig()`; if `SignKey` is empty, requests fail closed with `403 Forbidden`.
- Default signing uses HMAC-SHA256 (`AlgorithmHMACSHA256`). Opt-in legacy MD5 (`NewLegacyMD5Signature` / `GLIDE_SIGNATURE_ALGORITHM=md5-compat`) also verifies in constant time.

### Path and disk confinement

- `CleanRequestPath` and `CleanRelativePath` reject `.` and `..` segments, empty segments, leading slashes, backslashes, NUL bytes, ASCII control characters, Windows drive letters and `://` schemes both before and after percent-decoding.
- `ServeHTTP` and `laravelglide.Serve` reject encoded path separators (`%2f`, `%5c`) in `RawPath`.
- `LocalFilesystem` opens its root with Go's `os.OpenRoot` (`os.Root`), blocking symlink escapes out of the configured directory at the OS handle level.
- `WatermarkManipulator` loads overlays strictly from the dedicated `Watermarks` filesystem and validates `mark` with `CleanRelativePath`.
- Cache paths, including custom `CachePathFunc` results and `CacheWithFileExtensions` suffixes, pass through `CleanRelativePath`.

### Pre-decode pixel-bomb and CPU limits

`Limits.ValidateParams` runs before reading or decoding any image bytes, and `laravel-go-image` enforces header preflight budgets before allocating pixel buffers:

| Limit | Default | Purpose |
| --- | --- | --- |
| `MaxInputBytes` | `32 MiB` | Bounds compressed source bytes read from storage |
| `MaxDimension` | `8192` | Caps width and height of source, intermediate and output rasters |
| `MaxPixels` | `24,000,000` | Caps total pixels across frames |
| `MaxFrames` | `512` | Caps animated GIF frame count |
| `MaxDPR` | `8.0` | Caps accepted `dpr` multiplier |
| `MaxBlur` | `32` | Caps effective Gaussian blur passes |
| `MaxCropZoom` | `10.0` | Caps focal-point crop zoom (`fit=crop-x-y-zoom`) |
| `MaxWatermarkInputBytes` | `8 MiB` | Bounds compressed watermark file size |
| `MaxWatermarkDimension` | `4096` | Caps watermark width and height |
| `MaxWatermarkPixels` | `16,000,000` | Caps watermark pixel area (single frame) |

### HTTP hardening

- Responses always include `X-Content-Type-Options: nosniff` and an explicit `Content-Type`.
- Error responses emit standard status text (`400`, `403`, `404`, `415`, `500`) without exposing internal filesystem paths or OS error messages.
- SVG inputs are rejected by `laravel-go-image` (`image.ErrSVG`).

## What your application must still do

- Set a high-entropy `GLIDE_SIGN_KEY` (at least 32 random bytes) and never disable `RequireSignature` on a public route.
- Use HMAC-SHA256 (`NewSignature` / default `laravelglide`) for new deployments.
- Rate-limit image routes and configure a cache eviction policy (for example lifecycle expiration on S3 or periodic pruning on local cache storage) to bound long-term disk usage.
- Keep watermark assets on a dedicated, read-only disk separate from user uploads.
