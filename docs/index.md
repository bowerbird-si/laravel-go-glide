# laravel-go-glide guide

Go port of `league/glide` 4.2.1 for on-the-fly HTTP image manipulation, signed URLs, xxh3 disk caching and Laravel for Go integration.

Use the root `glide` package with any `net/http` server and zero framework dependencies, or import `laravelglide` to connect `go.laravel.com/storage` disks, `GLIDE_*` environment configuration, presets and signed URL helpers.

| If you want to... | Read |
| --- | --- |
| Install the module and run your first example | [Getting started](getting-started.md) |
| Look up every query parameter, fit mode, color and output format | [Manipulators and encoding](manipulators.md) |
| Mount the signed image route and configure disks in Laravel for Go | [Laravel integration](laravel.md) |
| Copy complete task-oriented recipes | [Cookbook](cookbook.md) |
| Map PHP `league/glide` classes and options to Go | [Migrating from PHP](migrating-from-php.md) |
| Review signing, path confinement and pixel-bomb limits | [Security and limits](security.md) |
| Diagnose sentinel errors, HTTP status codes and cache issues | [Troubleshooting](troubleshooting.md) |

Community package, not affiliated with Laravel.
