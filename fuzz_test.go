package glide

import (
	"testing"
)

func FuzzCleanRequestPath(f *testing.F) {
	seeds := []string{
		"photo.jpg",
		"/img/photo.jpg",
		"sub/dir/an%20image.png",
		"../secret.jpg",
		"%2e%2e%2fsecret.jpg",
		"%252e%252e/secret.jpg",
		"file:///etc/passwd",
		"C:\\windows\\system.ini",
		"a\x00b.jpg",
		"//evil.example/img.jpg",
		"",
	}
	for _, s := range seeds {
		f.Add(s, "img")
	}
	f.Fuzz(func(t *testing.T, raw, baseURL string) {
		cleaned, err := CleanRequestPath(raw, baseURL)
		if err != nil {
			return
		}
		// Any accepted path must also pass CleanRelativePath with no traversal.
		if _, err := CleanRelativePath(cleaned); err != nil {
			t.Fatalf("CleanRequestPath(%q, %q) returned %q which failed CleanRelativePath: %v", raw, baseURL, cleaned, err)
		}
	})
}

func FuzzCleanRelativePath(f *testing.F) {
	seeds := []string{
		"a.png",
		"a/b/c.jpg",
		"../a.png",
		"/abs.png",
		"a\\b.png",
		"a//b.png",
		"a/./b.png",
		"a\x00.png",
		"s3://bucket/a.png",
		"D:secret.png",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		cleaned, err := CleanRelativePath(raw)
		if err != nil {
			return
		}
		if cleaned == "" || cleaned[0] == '/' {
			t.Fatalf("invalid cleaned path %q from %q", cleaned, raw)
		}
	})
}

func FuzzParseColor(f *testing.F) {
	seeds := []string{
		"000", "fff", "f0a", "5000", "123456", "50000000",
		"rebeccapurple", "RED", "unknown", "", "zzzzzz", "99ffffff",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		c := ParseColor(raw)
		if c.Alpha < 0 || c.Alpha > 1 {
			t.Fatalf("ParseColor(%q) alpha out of range: %v", raw, c.Alpha)
		}
		_ = c.Formatted()
		_ = c.ImageColor()
	})
}

func FuzzParseDimension(f *testing.F) {
	seeds := []string{"100", "50w", "100h", "0w", "101w", "-5", "abc", "1e308", "NaN", "Inf"}
	for _, s := range seeds {
		f.Add(s, 200, 100, 2.0)
	}
	f.Fuzz(func(t *testing.T, raw string, w, h int, dpr float64) {
		if w <= 0 || w > 100000 || h <= 0 || h > 100000 || dpr <= 0 || dpr > 8 {
			return
		}
		_, _ = ParseDimension(w, h, dpr, raw)
	})
}

func FuzzValidateRequest(f *testing.F) {
	seeds := []struct {
		path, w, fit, sig string
	}{
		{"image.jpg", "100", "contain", "9978a40f1fc75fa64ac92ea9baf16ff3"},
		{"/image.jpg", "200", "crop-50-50-2", ""},
		{"../etc/passwd", "100", "fill", "deadbeef"},
		{"a\x00b", "1", "max", "0000"},
	}
	for _, s := range seeds {
		f.Add(s.path, s.w, s.fit, s.sig)
	}
	sig, _ := NewSignature("example-key")
	hmacSig, _ := NewHMACSignature("example-key")
	f.Fuzz(func(t *testing.T, p, w, fit, provided string) {
		params := Params{"w": w, "fit": fit, "s": provided}
		_ = sig.ValidateRequest(p, params)
		_ = hmacSig.ValidateRequest(p, params)
	})
}

func FuzzValidateParams(f *testing.F) {
	f.Add("100", "100", "2", "crop-50-50-2", "10", "50", "10,ff0000,expand", "jpg")
	f.Add("999999999999", "100", "8", "crop-50-50-99", "99999", "100", "99999,fff,expand", "invalid")
	limits := DefaultLimits()
	f.Fuzz(func(t *testing.T, w, h, dpr, fit, markw, blur, border, fm string) {
		params := Params{
			"w":      w,
			"h":      h,
			"dpr":    dpr,
			"fit":    fit,
			"markw":  markw,
			"blur":   blur,
			"border": border,
			"fm":     fm,
		}
		_ = limits.ValidateParams(params, 0)
		_ = limits.ValidateParams(params, 4_000_000)
	})
}
