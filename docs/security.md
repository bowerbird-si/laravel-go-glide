# Security and limits

Trust boundaries, URL signature enforcement, path confinement and pre-decode resource caps enforced by `laravel-go-glide`.

See [SECURITY.md](../SECURITY.md) for vulnerability reporting and [design/threat-model.md](../design/threat-model.md) for the full threat model.

## What the package enforces

### Constant-time signature check before work

- `Server.ServeHTTP`, `laravelglide.Serve` and `laravelglide.ResponseForRequest` parse raw queries strictly (`url.ParseQuery`), reject malformed queries and duplicate keys (`400 Bad Request`), and verify the `s` signature in constant time (`crypto/subtle.ConstantTimeCompare`) **before** resolving paths, checking cache or source storage, or decoding bytes.
- `RequireSignature` defaults to `true` in `laravelglide.DefaultConfig()`; if `SignKey` is empty, requests fail closed with `403 Forbidden`.
- Default signing uses HMAC-SHA256 (`AlgorithmHMACSHA256`). Opt-in legacy MD5 (`NewLegacyMD5Signature` / `GLIDE_SIGNATURE_ALGORITHM=md5-compat`) also verifies in constant time.
- `laravelglide.DirectResponse` skips signature checks and is strictly for trusted, server-generated paths and parameters.

### Path, cache and disk confinement

- `CleanRequestPath`, `CleanDecodedRequestPath` and `CleanRelativePath` reject `.` and `..` segments, empty segments, leading slashes, backslashes, NUL bytes, ASCII control characters, Windows drive letters and `://` schemes. `URLBuilder.GetURL` signs the canonical decoded path and escapes each segment via `url.PathEscape`; HTTP handlers decode once (`r.URL.Path`) so literal `%` and `#` filenames round-trip cleanly without double-decoding.
- `ServeHTTP` and `laravelglide.ResponseForRequest` reject encoded path separators (`%2f`, `%5c`) in `RawPath`.
- `LocalFilesystem` opens its root with Go's `os.OpenRoot` (`os.Root`), blocking symlink escapes out of the configured directory at the OS handle level. Use dedicated filesystem roots or separate disks rather than relying solely on a subdirectory prefix when strong isolation is required.
- `WatermarkManipulator` loads overlays strictly from the dedicated `Watermarks` filesystem and validates `mark` with `CleanRelativePath`.
- Cache entries and `DeleteCache` are scoped by source and watermark identity by default (opaque filesystems require an explicit `CacheNamespace`). Custom `CachePathFunc` outputs are confined within the server's cache namespace, and `CacheWithFileExtensions` restricts suffixes to safe raster extensions (`jpg`, `png`, `gif`, `webp`, `tiff`).
- `laravelglide.Package.Register` validates configured disk names at startup and rejects `config.ReadThroughDisk` disks with promotion enabled so fallback objects cannot be spooled before `MaxInputBytes` is enforced.

### Pre-decode pixel-bomb and CPU limits

`Limits.ValidateParams` runs before reading or decoding any image bytes, and `laravel-go-image` enforces header preflight budgets before allocating pixel buffers:

| Limit | Default | Purpose |
| --- | --- | --- |
| `MaxInputBytes` | `32 MiB` | Bounds compressed source bytes read from storage |
| `MaxOutputBytes` | `64 MiB` | Bounds encoded cache bytes before writing and when serving |
| `MaxDimension` | `8192` | Caps width and height of source, intermediate and output rasters |
| `MaxPixels` | `24,000,000` | Caps total pixels across frames |
| `MaxFrames` | `512` | Caps animated GIF frame count |
| `MaxDPR` | `8.0` | Caps accepted `dpr` multiplier |
| `MaxBlur` | `32` | Caps effective Gaussian blur passes |
| `MaxCropZoom` | `10.0` | Caps focal-point crop zoom (`fit=crop-x-y-zoom`) |
| `MaxWatermarkInputBytes` | `8 MiB` | Bounds compressed watermark file size |
| `MaxWatermarkDimension` | `4096` | Caps watermark width and height |
| `MaxWatermarkPixels` | `16,000,000` | Caps watermark pixel area (single frame) |
| `MaxConcurrentRenders` | `max(4, NumCPU)` | Bounds simultaneous cold renders (with per-key singleflight coalescing) |

### HTTP hardening

- Responses always include `X-Content-Type-Options: nosniff` and a `Content-Type` derived directly from actual raster magic bytes (`DetectSafeRasterMIME`), never trusting storage extension metadata. Non-raster cached payloads fail closed with `ErrUnsupportedFormat`.
- Error responses emit standard status text (`400`, `403`, `404`, `415`, `500`) without exposing internal filesystem paths or OS error messages.
- SVG inputs are rejected by `laravel-go-image` (`image.ErrSVG`).

## What your application must still do

- Set a high-entropy `GLIDE_SIGN_KEY` (at least 32 random bytes) and never disable `RequireSignature` on a public route.
- Use HMAC-SHA256 (`NewSignature` / default `laravelglide`) for new deployments.
- Rate-limit image routes and configure a cache eviction policy (for example lifecycle expiration on S3 or periodic pruning on local cache storage) to bound long-term disk usage.
- Keep watermark assets on a dedicated, read-only disk separate from user uploads.
