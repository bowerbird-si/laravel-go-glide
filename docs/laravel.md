# Laravel integration

Wire `laravelglide` into a Laravel for Go v0.3.0 application using `go.laravel.com/storage` disks, `GLIDE_*` environment variables, presets and signed URL helpers.

## Registering the package

Add `laravelglide.New` to `laravel.Options.Packages`. Environment variables are read first, followed by any Go callbacks in order:

```go
pkg := laravelglide.New(func(cfg *laravelglide.Config) {
	cfg.SourceDisk = "public"
	cfg.CacheDisk = "local"
	cfg.CachePathPrefix = "glide-cache"
	cfg.WatermarksDisk = "watermarks"
	cfg.Defaults = glide.Params{"fm": "webp", "q": "82"}
	cfg.Presets = map[string]glide.Params{
		"avatar": {"w": "128", "h": "128", "fit": "cover"},
		"card":   {"w": "640", "h": "360", "fit": "crop-50-35"},
	}
})
```

When `cfg.RegisterRoute` is `true` (the default), `Package.Register` mounts `GET <RoutePrefix>/{path...}` on the bare router (`app.Bare`) with route name `cfg.RouteName` (default `"glide.show"`). Mounting on the bare router skips session and CSRF middleware for cacheable image responses while keeping application context and storage disks available.

## Environment variables

| Variable | Field | Default |
| --- | --- | --- |
| `GLIDE_SOURCE_DISK` | `SourceDisk` | `""` (app default disk) |
| `GLIDE_SOURCE_PATH_PREFIX` | `SourcePathPrefix` | `""` |
| `GLIDE_CACHE_DISK` | `CacheDisk` | `""` (app default disk) |
| `GLIDE_CACHE_PATH_PREFIX` | `CachePathPrefix` | `"glide-cache"` |
| `GLIDE_CACHE_NAMESPACE` | `CacheNamespace` | `""` |
| `GLIDE_WATERMARKS_DISK` | `WatermarksDisk` | `""` (disabled) |
| `GLIDE_WATERMARKS_PATH_PREFIX` | `WatermarksPathPrefix` | `""` |
| `GLIDE_BASE_URL` | `BaseURL` | `"/img"` |
| `GLIDE_ROUTE_PREFIX` | `RoutePrefix` | `"/img"` |
| `GLIDE_ROUTE_NAME` | `RouteName` | `"glide.show"` |
| `GLIDE_REGISTER_ROUTE` | `RegisterRoute` | `true` |
| `GLIDE_SIGN_KEY` | `SignKey` | `""` |
| `GLIDE_SIGNATURE_ALGORITHM` | `SignatureAlgorithm` | `"hmac-sha256"` (`"md5-compat"` optional) |
| `GLIDE_REQUIRE_SIGNATURE` | `RequireSignature` | `true` |
| `GLIDE_GROUP_CACHE_IN_FOLDERS` | `GroupCacheInFolders` | `true` |
| `GLIDE_CACHE_WITH_FILE_EXTENSIONS` | `CacheWithFileExtensions` | `false` |
| `GLIDE_MAX_IMAGE_SIZE` | `MaxImageSize` | `0` (disabled) |
| `GLIDE_MAX_DIMENSION` | `Limits.MaxDimension` | `8192` |
| `GLIDE_MAX_PIXELS` | `Limits.MaxPixels` | `24000000` |
| `GLIDE_MAX_INPUT_BYTES` | `Limits.MaxInputBytes` | `33554432` (32 MiB) |
| `GLIDE_MAX_OUTPUT_BYTES` | `Limits.MaxOutputBytes` | `67108864` (64 MiB) |
| `GLIDE_MAX_BLUR` | `Limits.MaxBlur` | `32` |
| `GLIDE_MAX_DPR` | `Limits.MaxDPR` | `8` |
| `GLIDE_MAX_CONCURRENT_RENDERS` | `Limits.MaxConcurrentRenders` | `max(4, runtime.NumCPU())` |

## Signed URLs and responses

- `laravelglide.URL(ctx, "avatars/1.png", glide.Params{"p": "avatar"})` returns a signed URL using `cfg.BaseURL` and the configured signer.
- `laravelglide.ResponseForRequest(r)` is the request-aware controller helper for custom Laravel routes: it parses the query string strictly, rejects duplicate keys, verifies the URL signature in constant time before touching storage, and handles `304 Not Modified`.
- `laravelglide.Serve` is the `web.Handler` mounted on the image route (delegating to `ResponseForRequest`).
- `laravelglide.ServerFrom(ctx)` returns a `*glide.Server` backed by the configured `storage.Disk` instances and shared `RenderCoordinator` so you can call `MakeImage`, `DeleteCache` or `ImageAsBase64` from jobs and commands.
- `laravelglide.DirectResponse(ctx, "/img/avatars/1.png", params)` builds a `*web.Response` for **trusted, server-generated inputs only** without checking an HTTP signature. Never pass untrusted request paths or query parameters to `DirectResponse`.

## Storage disk validation

`Package.Register` validates that `SourceDisk`, `CacheDisk` and `WatermarksDisk` (when set) exist in `config.Filesystems.Disks`, and rejects `config.ReadThroughDisk` configurations with promotion enabled (`Promotion != config.PromoteNever`) so fallback objects cannot be spooled before `MaxInputBytes` is enforced. Use `Promotion: config.PromoteNever` if pointing Glide at a read-through disk.

## Clearing cached variants on upload update

When `GroupCacheInFolders` is enabled (the default), delete every cached variant for an updated source file:

```go
srv, err := laravelglide.ServerFrom(ctx)
if err != nil {
	return err
}
if err := srv.DeleteCache(ctx, "avatars/1.png"); err != nil {
	return err
}
```
