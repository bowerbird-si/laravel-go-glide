# Getting started

Install `laravel-go-glide`, sign an image URL, manipulate a raster image on the fly and cache the output in memory or on disk.

## Prerequisites

- Go 1.27 or newer
- For Laravel integration: `go.laravel.com` v0.3.0

## Install

```shellscript
go get github.com/bowerbird-si/laravel-go-glide
```

## Minimal runnable example

This example creates a synthetic PNG in memory, signs a resize URL with HMAC-SHA256, runs the manipulation through `glide.Server` and reads back the resized dimensions. CI compiles and runs this code in [`example_test.go`](../example_test.go).

```go
package glide_test

import (
	"context"
	"fmt"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
)

func Example() {
	src := glide.NewMemoryFilesystem()
	cache := glide.NewMemoryFilesystem()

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

## Framework setup

Register `laravelglide.New` in `laravel.Options.Packages` and set `GLIDE_SIGN_KEY` in the environment:

```go
pkg := laravelglide.New(func(cfg *laravelglide.Config) {
	cfg.SignKey = "replace-with-32-byte-secret-key"
	cfg.Presets = map[string]glide.Params{
		"thumb": {"w": "200", "h": "200", "fit": "cover"},
	}
})
```

By default `laravelglide` mounts `GET /img/{path...}` as a bare route, requires a valid HMAC-SHA256 signature and reads/writes using the configured Laravel storage disks.

## Next

- [Manipulators and encoding](manipulators.md) for all 14 manipulators and output formats.
- [Laravel integration](laravel.md) for `GLIDE_*` environment variables, presets and disk routing.
- [Security and limits](security.md) before exposing an image route on the internet.
