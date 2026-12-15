# Cookbook

Complete end-to-end recipes for signed preset serving, watermarked galleries, cache invalidation on upload replacement, and standalone `net/http` deployment.

Every recipe below is compiled and verified in [`laravelglide/cookbook_test.go`](../laravelglide/cookbook_test.go).

## 1. Serve signed thumbnail presets in Laravel for Go

**Goal:** Register Glide with named presets (`thumb`, `hero`), generate signed URLs in application handlers, and serve cached WebP images with `304 Not Modified` support.

**Setup:** Configure `GLIDE_SIGN_KEY` (at least 32 random bytes) and register `laravelglide.New` in `laravel.Options.Packages`.

```go
pkg := laravelglide.New(func(cfg *laravelglide.Config) {
	cfg.SignKey = signKey
	cfg.Defaults = glide.Params{"fm": "webp", "q": "80"}
	cfg.Presets = map[string]glide.Params{
		"thumb": {"w": "160", "h": "160", "fit": "cover"},
		"hero":  {"w": "1200", "h": "600", "fit": "crop-50-35"},
	}
})
```

Generate a signed URL for a stored photo:

```go
thumbURL, err := laravelglide.URL(ctx, "photos/banner.png", glide.Params{"p": "thumb"})
if err != nil {
	return err
}
```

**How it works and pitfalls:**
- `laravelglide.Serve` verifies the HMAC-SHA256 `s` parameter before touching storage or decoding the image. Unsigned or tampered URLs receive `403 Forbidden`.
- Responses include `Cache-Control: max-age=31536000, public`, `Expires`, `ETag`, `Last-Modified` and `X-Content-Type-Options: nosniff`. Repeat requests with `If-None-Match` return `304 Not Modified`.

## 2. Overlay watermarks from a dedicated disk

**Goal:** Apply a semi-transparent brand badge to product photos while keeping watermark files isolated from user uploads.

**Setup:** Define a separate storage disk for watermarks (for example `"watermarks"`) and set `cfg.WatermarksDisk = "watermarks"`.

```go
pkg := laravelglide.New(func(cfg *laravelglide.Config) {
	cfg.SignKey = signKey
	cfg.SourceDisk = "local"
	cfg.CacheDisk = "local"
	cfg.WatermarksDisk = "watermarks"
	cfg.Presets = map[string]glide.Params{
		"preview": {
			"w":         "600",
			"mark":      "badge.png",
			"markw":     "20w",
			"markpad":   "12",
			"markpos":   "bottom-right",
			"markalpha": "65",
			"fm":        "png",
		},
	}
})
```

**How it works and pitfalls:**
- `mark` is validated with `glide.CleanRelativePath` and resolved only inside `WatermarksDisk` (plus `WatermarksPathPrefix` when set). Any `..`, leading `/` or backslash returns `400 Bad Request` (`ErrInvalidPath`).
- Watermarks have their own resource budget (`MaxWatermarkDimension`, `MaxWatermarkPixels`, `MaxWatermarkInputBytes`).

## 3. Invalidate cached variants when a user replaces an image

**Goal:** Remove all previously generated thumbnails for an avatar path after overwriting the source image.

```go
if err := storage.Put(ctx, "avatars/42.png", updatedPNG); err != nil {
	return err
}
srv, err := laravelglide.ServerFrom(ctx)
if err != nil {
	return err
}
if err := srv.DeleteCache(ctx, "avatars/42.png"); err != nil {
	return err
}
```

**How it works and pitfalls:**
- `DeleteCache` removes the folder `<CachePathPrefix>/avatars/42.png/` containing every hashed variant for that source image.
- `DeleteCache` requires `GroupCacheInFolders: true` (the default); calling it on a flat cache returns `glide.ErrInvalidConfig`.

## 4. Run a standalone signed `net/http` image server

**Goal:** Serve local files with `os.Root` confinement and HMAC-SHA256 signatures without importing `go.laravel.com`.

```go
srcFS, err := glide.NewLocalFilesystem(sourceDir)
if err != nil {
	return err
}
defer func() { _ = srcFS.Close() }()

cacheFS, err := glide.NewLocalFilesystem(cacheDir)
if err != nil {
	return err
}
defer func() { _ = cacheFS.Close() }()

signer, err := glide.NewSignature(signKey)
if err != nil {
	return err
}

srv, err := glide.NewServer(glide.ServerConfig{
	Source:           srcFS,
	Cache:            cacheFS,
	BaseURL:          "img",
	Signer:           signer,
	RequireSignature: true,
	MaxImageSize:     2_000_000,
})
if err != nil {
	return err
}

mux := http.NewServeMux()
mux.Handle("/img/", srv)
```

**How it works and pitfalls:**
- `NewLocalFilesystem` uses Go's `os.OpenRoot` so symlinks inside `sourceDir` or `cacheDir` cannot escape the directory root.
- Always call `Close()` on `LocalFilesystem` when shutting down the process.
