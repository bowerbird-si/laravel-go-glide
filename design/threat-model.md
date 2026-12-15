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
  - `Server.ServeHTTP` and the Laravel adapter verify the URL signature (`s`
    parameter) **first**, before any path resolution, storage lookup, or image
    decoding.
  - Verification uses `crypto/subtle.ConstantTimeCompare` and rejects missing
    signatures (`ErrSignatureMissing`), empty keys (`ErrInvalidConfig`), control
    characters, and duplicate query parameter keys (preventing HTTP Parameter
    Pollution between proxy caches and the origin).
  - `NewHMACSignature` provides HMAC-SHA256 signing; `NewSignature` provides
    wire compatibility with `league/glide` 4.2.1 signed URLs.
  - `RequireSignature: true` fails closed (`403 Forbidden` / config error) if
    no signer is configured.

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
    confinement and blocking symlink escapes at the OS handle level.
  - `WatermarkManipulator` requires a dedicated `Watermarks` filesystem and
    validates `mark` with `CleanRelativePath` inside `WatermarksPathPrefix`.
  - Cache paths (including outputs from custom `CachePathFunc` callbacks and
    `cache_with_file_extensions` suffixes) are validated through
    `CleanRelativePath`.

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
    and `MaxWatermarkInputBytes` (default 8 MiB) for watermarks.
  - `laravel-go-image`'s header preflight enforces `MaxDimension` (default
    8192), `MaxPixels` (default 24M), and `MaxFrames` (default 512) before
    allocating pixel buffers; watermarks use separate stricter caps
    (`MaxWatermarkDimension` 4096, `MaxWatermarkPixels` 16M, single frame).
  - `BlurManipulator` caps Gaussian blur passes at `Limits.MaxBlur` (default 32).
  - `SizeManipulator` and `BorderManipulator` re-check every intermediate and
    expanded canvas dimension against `MaxDimension` and `MaxPixels` before
    allocating.
  - SVG uploads are rejected by `laravel-go-image` (`image.ErrSVG`).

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
