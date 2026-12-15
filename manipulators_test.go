package glide_test

import (
	"bytes"
	"context"
	"errors"
	stdimage "image"
	stdcolor "image/color"
	stdgif "image/gif"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
)

// makeSyntheticPNG generates a deterministic 4-quadrant test PNG (no external files).
func makeSyntheticPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img, err := image.Create(w, h)
	if err != nil {
		t.Fatalf("image.Create: %v", err)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c image.Color
			switch {
			case x < w/2 && y < h/2:
				c = image.ColorRGBA(220, 40, 40, 255) // top-left: red
			case x >= w/2 && y < h/2:
				c = image.ColorRGBA(40, 200, 40, 255) // top-right: green
			case x < w/2 && y >= h/2:
				c = image.ColorRGBA(40, 40, 220, 255) // bottom-left: blue
			default:
				c = image.ColorRGBA(240, 220, 40, 128) // bottom-right: semi-transparent yellow
			}
			img.DrawPixel(x, y, c)
		}
	}
	enc, err := img.ToPNG()
	if err != nil {
		t.Fatalf("ToPNG: %v", err)
	}
	return enc.Bytes()
}

func makeWatermarkPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img, err := image.Create(w, h)
	if err != nil {
		t.Fatalf("image.Create: %v", err)
	}
	img.Fill(image.ColorRGBA(255, 255, 255, 255))
	enc, err := img.ToPNG()
	if err != nil {
		t.Fatalf("ToPNG: %v", err)
	}
	return enc.Bytes()
}

func TestManipulatorPipeline(t *testing.T) {
	ctx := context.Background()
	srcBytes := makeSyntheticPNG(t, 40, 20)
	wmFS := glide.NewMemoryFilesystem()
	if err := wmFS.Write(ctx, "logo.png", makeWatermarkPNG(t, 10, 10)); err != nil {
		t.Fatalf("write watermark: %v", err)
	}

	limits := glide.DefaultLimits()
	api := glide.NewAPI(nil, glide.DefaultManipulators(0, wmFS, "", limits), limits, 0)

	t.Run("orientation-90", func(t *testing.T) {
		enc, err := api.Run(ctx, srcBytes, glide.Params{"or": "90", "fm": "png"})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		out, err := image.Read(enc.Bytes())
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if out.Width() != 20 || out.Height() != 40 {
			t.Fatalf("or=90 dims = %dx%d, want 20x40", out.Width(), out.Height())
		}
	})

	t.Run("crop-clamped", func(t *testing.T) {
		enc, err := api.Run(ctx, srcBytes, glide.Params{"crop": "30,30,25,10", "fm": "png"})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		out, _ := image.Read(enc.Bytes())
		if out.Width() != 15 || out.Height() != 10 {
			t.Fatalf("crop dims = %dx%d, want 15x10", out.Width(), out.Height())
		}
	})

	t.Run("size-fit-modes", func(t *testing.T) {
		cases := []struct {
			params glide.Params
			w, h   int
		}{
			{glide.Params{"w": "20", "fm": "png"}, 20, 10},
			{glide.Params{"w": "20", "dpr": "2", "fm": "png"}, 40, 20},
			{glide.Params{"w": "80", "h": "80", "fit": "max", "fm": "png"}, 40, 20},
			{glide.Params{"w": "20", "h": "20", "fit": "stretch", "fm": "png"}, 20, 20},
			{glide.Params{"w": "20", "h": "20", "fit": "cover", "fm": "png"}, 20, 20},
			{glide.Params{"w": "20", "h": "20", "fit": "crop-top-left", "fm": "png"}, 20, 20},
			{glide.Params{"w": "20", "h": "20", "fit": "crop-25-75-1.5", "fm": "png"}, 20, 20},
			{glide.Params{"w": "60", "h": "60", "fit": "fill", "fm": "png"}, 60, 60},
			{glide.Params{"w": "60", "h": "60", "fit": "fill-max", "fm": "png"}, 60, 60},
		}
		for _, tc := range cases {
			enc, err := api.Run(ctx, srcBytes, tc.params)
			if err != nil {
				t.Fatalf("params %v: %v", tc.params, err)
			}
			out, _ := image.Read(enc.Bytes())
			if out.Width() != tc.w || out.Height() != tc.h {
				t.Errorf("params %v: dims = %dx%d, want %dx%d", tc.params, out.Width(), out.Height(), tc.w, tc.h)
			}
		}
	})

	t.Run("max-image-size", func(t *testing.T) {
		limited := glide.NewAPI(nil, glide.DefaultManipulators(400, nil, "", limits), limits, 400)
		enc, err := limited.Run(ctx, srcBytes, glide.Params{"w": "40", "h": "40", "fit": "stretch", "fm": "png"})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		out, _ := image.Read(enc.Bytes())
		if out.Width()*out.Height() > 400 {
			t.Fatalf("max_image_size exceeded: %dx%d = %d", out.Width(), out.Height(), out.Width()*out.Height())
		}
	})

	t.Run("color-and-effects", func(t *testing.T) {
		for _, p := range []glide.Params{
			{"bri": "20", "fm": "png"},
			{"con": "-15", "fm": "png"},
			{"gam": "1.5", "fm": "png"},
			{"sharp": "25", "fm": "png"},
			{"blur": "3", "fm": "png"},
			{"pixel": "4", "fm": "png"},
			{"filt": "greyscale", "fm": "png"},
			{"filt": "sepia", "fm": "png"},
			{"flip": "h", "fm": "png"},
			{"flip": "v", "fm": "png"},
			{"flip": "both", "fm": "png"},
			{"bg": "00ff00", "fm": "png"},
		} {
			enc, err := api.Run(ctx, srcBytes, p)
			if err != nil {
				t.Fatalf("params %v: %v", p, err)
			}
			if len(enc.Bytes()) == 0 {
				t.Fatalf("params %v produced empty output", p)
			}
		}
	})

	t.Run("flip-horizontal-and-vertical", func(t *testing.T) {
		encH, err := api.Run(ctx, srcBytes, glide.Params{"flip": "h", "fm": "png"})
		if err != nil {
			t.Fatalf("flip=h: %v", err)
		}
		outH, _ := image.Read(encH.Bytes())
		// Top-left was red (220,40,40), top-right was green (40,200,40). After flip=h, top-left is green.
		c, _ := outH.PickColor(2, 2)
		if c.G < 180 || c.R > 60 {
			t.Fatalf("flip=h top-left pixel = %+v, want green", c)
		}

		encV, err := api.Run(ctx, srcBytes, glide.Params{"flip": "v", "fm": "png"})
		if err != nil {
			t.Fatalf("flip=v: %v", err)
		}
		outV, _ := image.Read(encV.Bytes())
		// After flip=v, top-left is blue (40,40,220).
		c, _ = outV.PickColor(2, 2)
		if c.B < 180 || c.R > 60 {
			t.Fatalf("flip=v top-left pixel = %+v, want blue", c)
		}
	})

	t.Run("borders", func(t *testing.T) {
		encExpand, err := api.Run(ctx, srcBytes, glide.Params{"border": "4,ff0000,expand", "fm": "png"})
		if err != nil {
			t.Fatalf("border expand: %v", err)
		}
		outExpand, _ := image.Read(encExpand.Bytes())
		if outExpand.Width() != 48 || outExpand.Height() != 28 {
			t.Fatalf("border expand dims = %dx%d, want 48x28", outExpand.Width(), outExpand.Height())
		}

		encShrink, err := api.Run(ctx, srcBytes, glide.Params{"border": "2,00ff00,shrink", "fm": "png"})
		if err != nil {
			t.Fatalf("border shrink: %v", err)
		}
		outShrink, _ := image.Read(encShrink.Bytes())
		if outShrink.Width() != 40 || outShrink.Height() != 20 {
			t.Fatalf("border shrink dims = %dx%d, want 40x20", outShrink.Width(), outShrink.Height())
		}

		encOverlay, err := api.Run(ctx, srcBytes, glide.Params{"border": "3,000000,overlay", "fm": "png"})
		if err != nil {
			t.Fatalf("border overlay: %v", err)
		}
		outOverlay, _ := image.Read(encOverlay.Bytes())
		c, _ := outOverlay.PickColor(0, 0)
		if c.R != 0 || c.G != 0 || c.B != 0 || c.A != 255 {
			t.Fatalf("border overlay corner = %+v, want opaque black", c)
		}
	})

	t.Run("watermark", func(t *testing.T) {
		enc, err := api.Run(ctx, srcBytes, glide.Params{
			"mark":      "logo.png",
			"markw":     "25w",
			"markpos":   "top-left",
			"markpad":   "2",
			"markalpha": "100",
			"fm":        "png",
		})
		if err != nil {
			t.Fatalf("watermark: %v", err)
		}
		out, _ := image.Read(enc.Bytes())
		c, _ := out.PickColor(3, 3)
		if c.R != 255 || c.G != 255 || c.B != 255 {
			t.Fatalf("watermark pixel at (3,3) = %+v, want white", c)
		}
	})

	t.Run("formats", func(t *testing.T) {
		for _, tc := range []struct {
			fm   string
			mime string
		}{
			{"jpg", "image/jpeg"},
			{"pjpg", "image/jpeg"},
			{"png", "image/png"},
			{"gif", "image/gif"},
			{"webp", "image/webp"},
			{"tiff", "image/tiff"},
		} {
			enc, err := api.Run(ctx, srcBytes, glide.Params{"fm": tc.fm, "q": "80"})
			if err != nil {
				t.Fatalf("fm=%s: %v", tc.fm, err)
			}
			if enc.MediaType() != tc.mime {
				t.Errorf("fm=%s mime = %q, want %q", tc.fm, enc.MediaType(), tc.mime)
			}
		}

		for _, unsup := range []string{"avif", "heic", "jxl"} {
			if _, err := api.Run(ctx, srcBytes, glide.Params{"fm": unsup}); !errors.Is(err, glide.ErrUnsupportedFormat) {
				t.Errorf("fm=%s err = %v, want ErrUnsupportedFormat", unsup, err)
			}
		}
		if _, err := api.Run(ctx, srcBytes, glide.Params{"fm": "bogus"}); !errors.Is(err, glide.ErrInvalidFormat) {
			t.Errorf("fm=bogus err = %v, want ErrInvalidFormat", err)
		}
	})

	t.Run("effect-regression-assertions", func(t *testing.T) {
		// Build a smooth horizontal gradient PNG so contrast, gamma, pixelate, blur, and sharpen
		// produce measurable pixel changes (catching any accidental no-op).
		grad, err := image.Create(32, 16)
		if err != nil {
			t.Fatalf("Create gradient: %v", err)
		}
		for y := 0; y < 16; y++ {
			for x := 0; x < 32; x++ {
				v := uint8(x * 8)
				grad.DrawPixel(x, y, image.ColorRGB(v, v/2+40, 255-v))
			}
		}
		gradPNG, err := grad.ToPNG()
		if err != nil {
			t.Fatalf("ToPNG: %v", err)
		}
		baseBytes := gradPNG.Bytes()

		sumDiff := func(a, b *image.Image) int {
			total := 0
			for y := 0; y < a.Height(); y++ {
				for x := 0; x < a.Width(); x++ {
					ca, _ := a.PickColor(x, y)
					cb, _ := b.PickColor(x, y)
					ac, bc := ca.Channels(), cb.Channels()
					for ch := range 3 {
						d := int(ac[ch]) - int(bc[ch])
						if d < 0 {
							d = -d
						}
						total += d
					}
				}
			}
			return total
		}

		for _, tc := range []struct {
			name   string
			params glide.Params
		}{
			{"contrast-plus", glide.Params{"con": "40", "fm": "png"}},
			{"contrast-minus", glide.Params{"con": "-40", "fm": "png"}},
			{"gamma-bright", glide.Params{"gam": "2.2", "fm": "png"}},
			{"gamma-dark", glide.Params{"gam": "0.4", "fm": "png"}},
			{"pixelate-4", glide.Params{"pixel": "4", "fm": "png"}},
			{"blur-5", glide.Params{"blur": "5", "fm": "png"}},
			{"sharpen-50", glide.Params{"sharp": "50", "fm": "png"}},
		} {
			enc, err := api.Run(ctx, baseBytes, tc.params)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			out, err := image.Read(enc.Bytes())
			if err != nil {
				t.Fatalf("%s read: %v", tc.name, err)
			}
			if diff := sumDiff(grad, out); diff == 0 {
				t.Errorf("%s produced zero pixel difference from unmodified source", tc.name)
			}
		}

		// Pixelate=4 must produce uniform pixels inside a 4x4 block.
		pixEnc, err := api.Run(ctx, baseBytes, glide.Params{"pixel": "4", "fm": "png"})
		if err != nil {
			t.Fatalf("pixel=4: %v", err)
		}
		pixImg, _ := image.Read(pixEnc.Bytes())
		c0, _ := pixImg.PickColor(4, 4)
		c1, _ := pixImg.PickColor(7, 7)
		if c0 != c1 {
			t.Errorf("pixel=4 block (4,4)=%+v != (7,7)=%+v", c0, c1)
		}
	})

	t.Run("scientific-width-and-max-image-size-clamping", func(t *testing.T) {
		// Scientific notation w=2e1 and trailing-suffix w=2e1px must both resolve to 20
		// (matching PHP (int)"2e1" == 20 and (int)"2e1px" == 20), while w=2e resolves to 2.
		for _, tc := range []struct {
			w    string
			want int
		}{
			{"2e1", 20},
			{"2e1px", 20},
			{"1.5e1px", 15},
			{"2e", 2},
		} {
			encSci, err := api.Run(ctx, srcBytes, glide.Params{"w": tc.w, "fm": "png"})
			if err != nil {
				t.Fatalf("w=%s: %v", tc.w, err)
			}
			outSci, _ := image.Read(encSci.Bytes())
			if outSci.Width() != tc.want {
				t.Fatalf("w=%s width = %d, want %d", tc.w, outSci.Width(), tc.want)
			}
		}

		// 100x1 with MaxImageSize=10 must never exceed area 10 even when short axis clamps to 1.
		capped := glide.NewAPI(nil, glide.DefaultManipulators(10, nil, "", limits), limits, 10)
		encCap, err := capped.Run(ctx, srcBytes, glide.Params{"w": "100", "h": "1", "fit": "stretch", "fm": "png"})
		if err != nil {
			t.Fatalf("100x1 max=10: %v", err)
		}
		outCap, _ := image.Read(encCap.Bytes())
		if outCap.Width()*outCap.Height() > 10 {
			t.Fatalf("100x1 with MaxImageSize=10 produced %dx%d (area %d > 10)", outCap.Width(), outCap.Height(), outCap.Width()*outCap.Height())
		}

		// Expanding border exceeding MaxImageSize must be rejected.
		if _, err := capped.Run(ctx, srcBytes, glide.Params{"w": "2", "h": "2", "fit": "stretch", "border": "5,ff0000,expand", "fm": "png"}); !errors.Is(err, glide.ErrLimitExceeded) {
			t.Fatalf("border expand over MaxImageSize err = %v, want ErrLimitExceeded", err)
		}
	})

	t.Run("pjpg-writes-baseline-sof0", func(t *testing.T) {
		enc, err := api.Run(ctx, srcBytes, glide.Params{"fm": "pjpg"})
		if err != nil {
			t.Fatalf("fm=pjpg: %v", err)
		}
		data := enc.Bytes()
		hasSOF0 := false
		hasSOF2 := false
		for i := 0; i+1 < len(data); i++ {
			if data[i] == 0xFF {
				if data[i+1] == 0xC0 {
					hasSOF0 = true
				}
				if data[i+1] == 0xC2 {
					hasSOF2 = true
				}
			}
		}
		if !hasSOF0 || hasSOF2 {
			t.Fatalf("fm=pjpg JPEG markers: SOF0=%v SOF2=%v, want baseline SOF0=true SOF2=false", hasSOF0, hasSOF2)
		}
	})

	t.Run("animated-gif-preserves-frames-delays-and-loop", func(t *testing.T) {
		pal := stdcolor.Palette{
			stdcolor.RGBA{220, 40, 40, 255},
			stdcolor.RGBA{40, 200, 40, 255},
			stdcolor.RGBA{40, 40, 220, 255},
		}
		f0 := stdimage.NewPaletted(stdimage.Rect(0, 0, 16, 16), pal)
		f1 := stdimage.NewPaletted(stdimage.Rect(0, 0, 16, 16), pal)
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				if x < 8 {
					f0.SetColorIndex(x, y, 0)
					f1.SetColorIndex(x, y, 1)
				} else {
					f0.SetColorIndex(x, y, 2)
					f1.SetColorIndex(x, y, 0)
				}
			}
		}
		var buf bytes.Buffer
		if err := stdgif.EncodeAll(&buf, &stdgif.GIF{
			Image:     []*stdimage.Paletted{f0, f1},
			Delay:     []int{12, 25},
			LoopCount: 3,
		}); err != nil {
			t.Fatalf("EncodeAll: %v", err)
		}
		animBytes := buf.Bytes()

		for _, tc := range []struct {
			name   string
			params glide.Params
		}{
			{"gam", glide.Params{"gam": "1.8", "fm": "gif"}},
			{"sharp", glide.Params{"sharp": "40", "fm": "gif"}},
			{"pixel", glide.Params{"pixel": "4", "fm": "gif"}},
			{"bri-con", glide.Params{"bri": "10", "con": "20", "fm": "gif"}},
			{"blur", glide.Params{"blur": "2", "fm": "gif"}},
		} {
			enc, err := api.Run(ctx, animBytes, tc.params)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			decoded, err := stdgif.DecodeAll(bytes.NewReader(enc.Bytes()))
			if err != nil {
				t.Fatalf("%s decode: %v", tc.name, err)
			}
			if len(decoded.Image) != 2 {
				t.Errorf("%s frame count = %d, want 2", tc.name, len(decoded.Image))
			}
			if len(decoded.Delay) != 2 || decoded.Delay[0] != 12 || decoded.Delay[1] != 25 {
				t.Errorf("%s delays = %v, want [12 25]", tc.name, decoded.Delay)
			}
			if decoded.LoopCount != 3 {
				t.Errorf("%s loopCount = %d, want 3", tc.name, decoded.LoopCount)
			}
		}
	})
}
