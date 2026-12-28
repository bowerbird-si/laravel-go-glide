# laravel-go-glide

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-glide/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-glide/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/laravel-go-glide) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/go-glide/) [![PHP parity: full](https://img.shields.io/badge/parity-full%20%C2%B7%20153%20fixtures-brightgreen?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Go port of [`league/glide`](https://github.com/thephpleague/glide): on-the-fly HTTP image manipulation server with signed URLs, caching and Laravel integration.

It implements Glide 4.2.1's 14-manipulator pipeline, xxh3 disk cache, presets, defaults, URL builder and constant-time URL signatures on pure-Go [`laravel-go-image`](https://github.com/bowerbird-si/laravel-go-image) codecs, verified against 153 shared PHP-generated fixtures.

**Status:** in development, not released yet.

## Quick start

```sh
go get github.com/bowerbird-si/laravel-go-glide
```

```go
package glide_test

import (
	"context"
	"fmt"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
)

// The quick start: the README shows this example, and CI compiles and runs it.
func Example() {
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

	// Create a synthetic 80x40 PNG in memory.
	canvas, err := image.Create(80, 40)
	if err != nil {
		panic(err)
	}
	canvas.Fill(image.ColorRGB(40, 120, 200))
	encoded, err := canvas.ToPNG()
	if err != nil {
		panic(err)
	}
	if err := src.Write(context.Background(), "photos/sample.png", encoded.Bytes()); err != nil {
		panic(err)
	}

	signer, err := glide.NewHMACSignature("replace-with-a-32-byte-secret-key")
	if err != nil {
		panic(err)
	}
	urls := glide.NewURLBuilder("https://cdn.example.test/img", signer)
	signedURL, err := urls.GetURL("photos/sample.png", glide.Params{"w": "40", "fm": "png"})
	if err != nil {
		panic(err)
	}

	server, err := glide.NewServer(glide.ServerConfig{
		Source:  src,
		Cache:   cache,
		BaseURL: "img",
		Signer:  signer,
	})
	if err != nil {
		panic(err)
	}
	resp, err := server.ImageResponse(context.Background(), "img/photos/sample.png", glide.Params{"w": "40", "fm": "png"})
	if err != nil {
		panic(err)
	}

	out, err := image.Read(resp.Body)
	if err != nil {
		panic(err)
	}
	fmt.Println(signedURL[:35], resp.ContentType, out.Width(), out.Height())
	// Output: https://cdn.example.test/img/photos image/png 40 20
}
```

The same code is in [`example_test.go`](example_test.go); CI compiles and runs it.

## PHP parity

<!-- kit:parity -->
Follows [league/glide](https://github.com/thephpleague/glide) 4.2.1 (commit `1a30fd6d47e9`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| full | 45 | 39 | 6 | 0 | 153 | 2026-12-15 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-glide/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

- **Default URL signatures (`signature.hmac`):** `NewSignature`, `SignatureFactoryCreate` and `URLBuilderFactoryCreate` sign URLs with HMAC-SHA256 and verify signatures in constant time. Use `NewLegacyMD5Signature` or `GLIDE_SIGNATURE_ALGORITHM=md5-compat` when interoperability with existing PHP Glide 4.x MD5 signatures is required (also verified in constant time).
- **Unsupported output formats (`api.encoder.unsupported-formats`):** Built on pure-Go `laravel-go-image`, which encodes JPEG, PNG, GIF, WebP and TIFF; `fm=avif`, `fm=heic` and `fm=jxl` return `ErrUnsupportedFormat`.
- **Progressive JPEG and interlacing (`api.encoder.progressive-interlace`):** `fm=pjpg` produces baseline `image/jpeg` (with `.jpg` cache extension when `CacheWithFileExtensions` is enabled) and `interlace` does not switch encoders to progressive/interlaced output.
- **JPEG shrink-on-load (`api.decoder.shrink-on-load`):** Decoding runs in pure Go through `laravel-go-image` with pre-decode dimension, pixel, frame and byte-size limits rather than native `libjpeg`/`Imagick` FFI.
- **EXIF temp directory (`server.temp-dir`):** EXIF orientation decoding runs in memory via `laravel-go-image` and needs no temporary directory on disk.
- **Factory extension points and Laravel adapter (`server.factory`):** Go wires pure-Go `laravel-go-image`, `glide.Response`, `net/http.Handler` and the bundled `laravelglide` adapter directly rather than PHP mutable factory hooks (PHP's Laravel integration is published separately); custom manipulators remain configurable via `NewAPI`.
- **Cache isolation:** `NewServer` scopes cache keys by source and watermark identity by default so servers sharing a cache cannot collide; opt in to `UnscopedCachePath: true` only for dedicated single-source caches needing PHP's raw `<sourcePath>/<xxh3>` layout.
- **Pixel tolerances:** Resampling, blur, sharpen, contrast, gamma, sepia and lossy JPEG/WebP encoders differ slightly at the pixel level from PHP GD (`libgd`); conformance tests assert exact dimensions, MIME types and reviewed channel tolerances in [`conformance_test.go`](conformance_test.go).

## Installation and configuration

Install the module:

```sh
go get github.com/bowerbird-si/laravel-go-glide
```

Use the root `glide` package directly with `net/http`, or register `laravelglide.New` in `laravel.Options.Packages` to connect `go.laravel.com/storage` disks, `GLIDE_*` environment variables, presets and the signed `GET /img/{path...}` route.

See the [guide](docs/index.md) for all manipulators, Laravel configuration, cookbook recipes and security limits.

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-glide` | `go.laravel.com` v0.4.0 | v0.4.0 | v0.4.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
33 tests · 153 PHP fixtures · 6 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-glide`](https://github.com/bowerbird-si/laravel-rust-glide): the Rust version of this package.
- [`laravel-go-image`](https://github.com/bowerbird-si/laravel-go-image): pure-Go image codecs and transforms powering Glide manipulations.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [league/glide](https://github.com/thephpleague/glide). Its licence notice is in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.
