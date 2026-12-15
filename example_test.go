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
