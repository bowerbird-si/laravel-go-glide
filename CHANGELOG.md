# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.1.0] - 2026-12-15

### Added

- Core framework-free `glide` package porting `league/glide` 4.2.1 on pure-Go `laravel-go-image`: all 14 manipulators (`or`, `crop`, `w`/`h`/`fit`/`dpr`, `bri`, `con`, `gam`, `sharp`, `filt`, `flip`, `blur`, `pixel`, `mark*`, `bg`, `border`), `fm`/`q` encoder, `Server`, xxh3 cache paths with default source/watermark/size isolation, presets and defaults, HTTP response headers (`ETag`, `Last-Modified`, `Cache-Control`, `Expires`, `304 Not Modified`, `X-Content-Type-Options: nosniff`), and singleflight cold-render coordination.
- Constant-time HMAC-SHA256 URL signing by default (`NewSignature`, `SignatureFactoryCreate`, `URLBuilder`) plus opt-in legacy MD5 mode (`NewLegacyMD5Signature`) for existing PHP Glide 4.x URLs.
- Security hardening and pre-decode resource caps: `os.Root`-confined `LocalFilesystem`, strict path and query validation, magic-byte raster MIME sniffing, separate input/output byte limits, pixel-bomb and animated-GIF caps, and watermark filesystem confinement.
- `laravelglide` Laravel for Go v0.3.0 adapter with `go.laravel.com/storage` disk integration, `GLIDE_*` environment configuration, bare signed image route, `ResponseForRequest` controller helper, `DirectResponse`, `URL`, and `ServerFrom`.
- 153 normative PHP parity fixtures synced with `bowerbird-si/laravel-rust-glide`, package documentation, and fuzz targets.
