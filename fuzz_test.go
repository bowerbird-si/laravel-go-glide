package glide

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-image"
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
		{"/img/photo 100%.png", "200", "crop-50-50-2", ""},
		{"photo #1.png", "50", "cover", "deadbeef"},
		{"../etc/passwd", "100", "fill", "deadbeef"},
		{"a\x00b", "1", "max", "0000"},
	}
	for _, s := range seeds {
		f.Add(s.path, s.w, s.fit, s.sig)
	}
	hmacSig, _ := NewHMACSignature("example-key")
	md5Sig, _ := NewLegacyMD5Signature("example-key")
	builder := NewURLBuilder("/img", hmacSig)

	f.Fuzz(func(t *testing.T, p, w, fit, provided string) {
		params := Params{"w": w, "fit": fit, "s": provided}
		_ = hmacSig.ValidateRequest(p, params)
		_ = md5Sig.ValidateRequest(p, params)

		// Positive and tamper properties for control-char-free inputs.
		if !hasControlOrNull(p) && !hasControlOrNull(w) && !hasControlOrNull(fit) {
			for _, signer := range []*Signature{hmacSig, md5Sig} {
				signed := signer.AddSignature(p, Params{"w": w, "fit": fit})
				if err := signer.ValidateRequest(p, signed); err != nil {
					t.Fatalf("freshly signed request failed validation: %v", err)
				}
				tampered := signed.Clone()
				if strings.HasPrefix(tampered["s"], "0") {
					tampered["s"] = "1" + tampered["s"][1:]
				} else {
					tampered["s"] = "0" + tampered["s"][1:]
				}
				if err := signer.ValidateRequest(p, tampered); err == nil {
					t.Fatalf("tampered signature passed validation")
				}
			}
		}

		// URLBuilder -> url.Parse -> signature + storage path round-trip property.
		rawURL, err := builder.GetURL(p, Params{"w": w, "fit": fit})
		if err != nil {
			return
		}
		parsed, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("GetURL(%q) produced unparseable URL %q: %v", p, rawURL, err)
		}
		if parsed.Host != "" || parsed.Fragment != "" {
			t.Fatalf("root-relative GetURL(%q) leaked host/fragment in %q", p, rawURL)
		}
		qParams, err := ParseStrictQuery(parsed.RawQuery)
		if err != nil {
			t.Fatalf("GetURL(%q) produced invalid query %q: %v", p, parsed.RawQuery, err)
		}
		if err := hmacSig.ValidateRequest(parsed.Path, qParams); err != nil {
			t.Fatalf("round-trip signature validation failed for %q -> %q: %v", p, rawURL, err)
		}
		gotStorage, err := CleanDecodedRequestPath(parsed.Path, "img")
		if err != nil {
			t.Fatalf("round-trip decoded path rejected for %q -> %q: %v", p, parsed.Path, err)
		}
		wantStorage, _ := CleanRelativePath(strings.Trim(p, "/"))
		if gotStorage != wantStorage {
			t.Fatalf("round-trip storage key mismatch: got %q, want %q (url=%q)", gotStorage, wantStorage, rawURL)
		}
	})
}

func FuzzValidateParams(f *testing.F) {
	f.Add("100", "100", "2", "crop-50-50-2", "10", "50", "10,ff0000,expand", "jpg")
	f.Add("999999999999", "100", "8", "crop-50-50-99", "99999", "100", "99999,fff,expand", "invalid")
	f.Add("2e1", "1", "1", "stretch", "", "", "", "png")
	f.Add("2e1px", "", "1", "contain", "", "", "", "png")
	f.Add("", "100", "2", "crop", "", "", "", "png")
	limits := DefaultLimits()
	baseImg, err := image.Create(16, 12)
	if err != nil {
		f.Fatalf("image.Create: %v", err)
	}
	sizer := SizeManipulator{MaxImageSize: 64, Limits: limits}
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
		if err := limits.ValidateParams(params, 64); err == nil {
			out, runErr := sizer.Run(context.Background(), baseImg.Clone(), params)
			if runErr == nil {
				ow, oh := out.Dimensions()
				if int64(ow)*int64(oh) > 64 && (params["w"] != "" || params["h"] != "") {
					pw, hasW := parsePositiveParamInt(w)
					ph, hasH := parsePositiveParamInt(h)
					if (hasW && pw > 0) || (hasH && ph > 0) {
						t.Fatalf("SizeManipulator(%q, %q, fit=%q, dpr=%q) rendered %dx%d > maxImageSize=64", w, h, fit, dpr, ow, oh)
					}
				}
			}
		}
		_ = limits.ValidateParams(params, 4_000_000)
		_ = limits.ValidateParams(params, 0)
	})
}
