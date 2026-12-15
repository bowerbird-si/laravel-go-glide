# Threat model: laravel-go-glide

This document records the trust boundaries, attacker capabilities, mitigations,
and residual responsibilities for `github.com/bowerbird-si/laravel-go-glide`
and its Laravel for Go adapter (`laravelglide`).

## Assets and trust boundaries

`laravel-go-glide` acts as an on-the-fly HTTP image manipulation server sitting
between untrusted HTTP clients and application storage disks (source images,
cached variants, and watermark overlays).

| Boundary | Trusted side | Untrusted side |
| --- | --- | --- |
| HTTP image route | Server configuration, signing key, storage roots, presets, resource limits | Request URL path, raw query parameters, `If-None-Match` / `If-Modified-Since` headers |
| Storage disks | Configured source, cache, and watermark filesystems and prefixes | Image file bytes (possibly user-uploaded), filename paths derived from requests |
| Watermark loader | Dedicated watermark filesystem and prefix | `mark`, `markw`, `markh`, `markx`, `marky`, `markpad`, `markfit`, `markpos`, `markalpha` query params |

## Threats and mitigations

### 1. Unauthorized image manipulation and cache-fill DoS (unsigned/forged URLs)

- **Threat:** An attacker requests arbitrary combinations of resize, blur,
  format, and crop parameters to exhaust CPU, memory, and cache disk space.
- **Mitigations:**
  - `Server.ServeHTTP`, `laravelglide.Serve`, and `laravelglide.ResponseForRequest`
    parse raw queries strictly with `url.ParseQuery`, reject malformed queries
    and duplicate keys, and verify the URL signature (`s` parameter) **first**,
    before any path resolution, storage lookup, or image decoding.
  - Verification uses `crypto/subtle.ConstantTimeCompare` and rejects missing
    signatures (`ErrSignatureMissing`), empty keys (`ErrInvalidConfig`), control
    characters, and duplicate query parameter keys (preventing HTTP Parameter
    Pollution between proxy caches and the origin).
  - `NewSignature` / `SignatureFactoryCreate` / `NewHMACSignature` sign URLs
    with HMAC-SHA256 by default; `NewLegacyMD5Signature` provides opt-in wire
    compatibility with `league/glide` 4.x signed URLs (also verified in constant
    time).
  - `RequireSignature: true` fails closed (`403 Forbidden` / config error) if
    no signer is configured.
  - `laravelglide.DirectResponse` is explicitly documented as trusted-input-only;
    untrusted HTTP requests must use `Serve` or `ResponseForRequest`.

### 2. Path traversal, absolute paths, and symlink escapes

- **Threat:** An attacker passes `../`, `%2e%2e%2f`, `%252e%252e`, backslashes,
  NUL bytes, Windows drive letters (`C:`), scheme prefixes (`file://`), or
  relies on symlinks to read or overwrite files outside the source, cache, or
  watermark root.
- **Mitigations:**
  - `CleanRequestPath` and `CleanRelativePath` reject empty segments, `.` and
    `..` segments, NUL bytes, ASCII control characters, backslashes, leading
    slashes, drive prefixes, and `://` schemes both before and after
    percent-decoding.
  - `ServeHTTP` rejects encoded path separators (`%2f`, `%5c`) in `RawPath`.
  - `LocalFilesystem` uses Go's `os.OpenRoot` (`os.Root`), enforcing directory
    confinement and blocking symlink escapes at the OS handle level. Prefixes
    within a shared disk are weaker boundaries than dedicated roots; use a
    dedicated disk/root where strict isolation is required.
  - `WatermarkManipulator` requires a dedicated `Watermarks` filesystem and
    validates `mark` with `CleanRelativePath` inside `WatermarksPathPrefix`.
  - Cache paths (including outputs from custom `CachePathFunc` callbacks) are
    scoped to the source/watermark security domain by default (`CacheNamespace`
    required for opaque filesystems unless `UnscopedCachePath` is opted in),
    validated through `CleanRelativePath`, and `CacheWithFileExtensions` emits
    only safe raster extensions (`jpg`, `png`, `gif`, `webp`, `tiff`).
  - `URLBuilder.GetURL` signs the canonical decoded URL path and escapes every
    segment via `url.PathEscape`; HTTP handlers decode once (`r.URL.Path`) and
    pass decoded paths to `ImageResponseDecoded` so literal `%` and `#`
    filenames round-trip without fragment or origin smuggling.

### 3. Pixel bombs, decompression bombs, and CPU exhaustion

- **Threat:** An attacker supplies a small compressed image whose header claims
  huge dimensions, or passes extreme `w`, `h`, `dpr`, `blur`, `border`,
  `crop-x-y-zoom`, or `markw`/`markh` parameters to trigger gigabyte allocations
  or excessive CPU work.
- **Mitigations:**
  - `Limits.ValidateParams` checks `fm`, integer-overflowing `w`/`h`, explicit
    dimensions multiplied by `dpr`, `MaxDPR`, `MaxCropZoom`, explicit
    `markw`/`markh`, and `border` widths **before reading or decoding** any
    image bytes.
  - `Filesystem.Read` enforces `MaxInputBytes` (default 32 MiB) for source files
    and `MaxWatermarkInputBytes` (default 8 MiB) for watermarks; `MaxOutputBytes`
    (default 64 MiB) bounds encoded outputs before caching and when reading
    cached responses.
  - `laravelglide.Package.Register` validates configured disk names exist and
    rejects `config.ReadThroughDisk` configurations with promotion enabled
    (`Promotion != config.PromoteNever`), avoiding unbounded fallback spooling
    before `GetWithLimit` runs.
  - `RenderCoordinator` coalesces concurrent cold renders for the same cache key
    and bounds simultaneous transforms to `MaxConcurrentRenders`.
  - `SizeManipulator` and `BorderManipulator` enforce `MaxImageSize` (using
    overflow-safe arithmetic even when one axis clamps to 1) as well as
    `MaxDimension` and `MaxPixels` before allocating resized or expanded canvases.
  - `ServeHTTP` and `laravelglide.ResponseForRequest` derive `Content-Type` from
    actual raster magic bytes (`DetectSafeRasterMIME`), never trusting storage
    extension metadata, and fail closed on non-raster cached payloads.

### 4. Content-type sniffing and error information leakage

- **Threat:** Serving manipulated bytes with an ambiguous MIME type or returning
  raw filesystem errors can enable MIME-sniffing XSS or disclose internal paths.
- **Mitigations:**
  - `ServeHTTP` and `laravelglide` always emit `X-Content-Type-Options: nosniff`
    alongside an explicit `Content-Type`.
  - HTTP error responses return standard status text (`400`, `403`, `404`, `415`,
    `500`) without exposing storage paths or underlying OS error messages.

## Application responsibilities

- Always enable URL signing (`GLIDE_SIGN_KEY` / `RequireSignature: true`) on
  publicly reachable image routes and keep the signing key secret (at least 32
  random bytes).
- Prefer `NewHMACSignature` (HMAC-SHA256) for new deployments where wire
  compatibility with legacy PHP-signed URLs is not required.
- Put rate limits and cache eviction policies in front of or alongside the cache
  disk to bound long-term disk usage.
- Keep watermark images on a dedicated, read-only disk separate from user
  uploads.
