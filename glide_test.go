package glide_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
)

func TestVersion(t *testing.T) {
	if glide.Version == "" {
		t.Fatal("Version must not be empty")
	}
}

func TestSignaturePHPParityVectors(t *testing.T) {
	sig, err := glide.NewLegacyMD5Signature("example")
	if err != nil {
		t.Fatalf("NewLegacyMD5Signature: %v", err)
	}

	// Exact vector from league/glide 4.2.1 SignatureTest.php.
	const want = "9978a40f1fc75fa64ac92ea9baf16ff3"
	got := sig.GenerateSignature("image.jpg", glide.Params{"w": "100"})
	if got != want {
		t.Fatalf("GenerateSignature = %q, want %q", got, want)
	}

	added := sig.AddSignature("image.jpg", glide.Params{"w": "100", "s": "stale"})
	if added["s"] != want {
		t.Fatalf("AddSignature s = %q, want %q", added["s"], want)
	}

	if err := sig.ValidateRequest("image.jpg", added); err != nil {
		t.Fatalf("ValidateRequest failed: %v", err)
	}
	if err := sig.ValidateRequest("/image.jpg", added); err != nil {
		t.Fatalf("ValidateRequest with leading slash failed: %v", err)
	}
	if err := sig.ValidateRequest("image.jpg", glide.Params{"w": "100"}); err != glide.ErrSignatureMissing {
		t.Fatalf("missing signature err = %v, want ErrSignatureMissing", err)
	}
	if err := sig.ValidateRequest("image.jpg", glide.Params{"w": "100", "s": "invalid"}); err != glide.ErrSignatureInvalid {
		t.Fatalf("invalid signature err = %v, want ErrSignatureInvalid", err)
	}
}

func TestHMACSignature(t *testing.T) {
	sig, err := glide.NewSignature("super-secret-key")
	if err != nil {
		t.Fatalf("NewSignature: %v", err)
	}
	if sig.Algorithm() != glide.AlgorithmHMACSHA256 {
		t.Fatalf("NewSignature Algorithm = %v, want HMACSHA256", sig.Algorithm())
	}

	factorySig, err := glide.SignatureFactoryCreate("super-secret-key")
	if err != nil {
		t.Fatalf("SignatureFactoryCreate: %v", err)
	}
	if factorySig.Algorithm() != glide.AlgorithmHMACSHA256 {
		t.Fatalf("SignatureFactoryCreate Algorithm = %v, want HMACSHA256", factorySig.Algorithm())
	}

	// Verify exact HMAC-SHA256 vector so reverting default to MD5 fails immediately.
	mac := hmac.New(sha256.New, []byte("super-secret-key"))
	mac.Write([]byte("photos/cat.jpg?h=100&w=200"))
	wantHex := hex.EncodeToString(mac.Sum(nil))

	signed := sig.AddSignature("/photos/cat.jpg", glide.Params{"w": "200", "h": "100"})
	if signed["s"] != wantHex {
		t.Fatalf("NewSignature HMAC-SHA256 signature = %q, want %q", signed["s"], wantHex)
	}
	factorySigned := factorySig.AddSignature("/photos/cat.jpg", glide.Params{"w": "200", "h": "100"})
	if factorySigned["s"] != wantHex {
		t.Fatalf("SignatureFactoryCreate HMAC-SHA256 signature = %q, want %q", factorySigned["s"], wantHex)
	}
	if err := sig.ValidateRequest("photos/cat.jpg", signed); err != nil {
		t.Fatalf("ValidateRequest: %v", err)
	}
	tampered := signed.Clone()
	tampered["w"] = "201"
	if err := sig.ValidateRequest("photos/cat.jpg", tampered); err != glide.ErrSignatureInvalid {
		t.Fatalf("tampered err = %v, want ErrSignatureInvalid", err)
	}
}

func TestURLBuilder(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		signKey string
		path    string
		params  glide.Params
		want    string
	}{
		{
			name:    "absolute",
			baseURL: "http://example.test",
			path:    "image.jpg",
			params:  glide.Params{"w": "100"},
			want:    "http://example.test/image.jpg?w=100",
		},
		{
			name:    "no-domain",
			baseURL: "",
			path:    "image.jpg",
			params:  glide.Params{"w": "100"},
			want:    "/image.jpg?w=100",
		},
		{
			name:    "domain-and-port",
			baseURL: "https://cdn.example.test:8443/img/",
			path:    "/sub/cat.jpg",
			params:  glide.Params{"h": "50", "w": "100"},
			want:    "https://cdn.example.test:8443/img/sub/cat.jpg?h=50&w=100",
		},
		{
			name:    "protocol-relative",
			baseURL: "//cdn.example.test/img",
			path:    "cat.jpg",
			params:  glide.Params{"w": "100"},
			want:    "//cdn.example.test/img/cat.jpg?w=100",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := glide.URLBuilderFactoryCreate(tc.baseURL, tc.signKey)
			if err != nil {
				t.Fatalf("URLBuilderFactoryCreate: %v", err)
			}
			got, err := b.GetURL(tc.path, tc.params)
			if err != nil {
				t.Fatalf("GetURL: %v", err)
			}
			if got != tc.want {
				t.Fatalf("GetURL = %q, want %q", got, tc.want)
			}
		})
	}

	// Test signed URL with legacy MD5 signer matches PHP UrlBuilderFactory vector.
	legacySig, err := glide.NewLegacyMD5Signature("example")
	if err != nil {
		t.Fatalf("NewLegacyMD5Signature: %v", err)
	}
	bLegacy := glide.NewURLBuilder("http://example.test", legacySig)
	gotLegacy, err := bLegacy.GetURL("image.jpg", glide.Params{"w": "100"})
	if err != nil {
		t.Fatalf("GetURL legacy: %v", err)
	}
	if wantLegacy := "http://example.test/image.jpg?s=9978a40f1fc75fa64ac92ea9baf16ff3&w=100"; gotLegacy != wantLegacy {
		t.Fatalf("legacy signed URL = %q, want %q", gotLegacy, wantLegacy)
	}

	// Default URLBuilderFactoryCreate signs with HMAC-SHA256.
	bHMAC, err := glide.URLBuilderFactoryCreate("http://example.test", "example")
	if err != nil {
		t.Fatalf("URLBuilderFactoryCreate: %v", err)
	}
	gotHMAC, err := bHMAC.GetURL("image.jpg", glide.Params{"w": "100"})
	if err != nil {
		t.Fatalf("GetURL HMAC: %v", err)
	}
	sigHMAC, _ := glide.SignatureFactoryCreate("example")
	wantHMAC := "http://example.test/image.jpg?s=" + sigHMAC.GenerateSignature("/image.jpg", glide.Params{"w": "100"}) + "&w=100"
	if gotHMAC != wantHMAC {
		t.Fatalf("HMAC signed URL = %q, want %q", gotHMAC, wantHMAC)
	}
}

func TestParseColor(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"000", "rgba(0, 0, 0, 1)"},
		{"5000", "rgba(0, 0, 0, 0.5)"},
		{"000000", "rgba(0, 0, 0, 1)"},
		{"50000000", "rgba(0, 0, 0, 0.5)"},
		{"black", "rgba(0, 0, 0, 1)"},
		{"RebeccaPurple", "rgba(102, 51, 153, 1)"},
		{"unknown", "rgba(255, 255, 255, 0)"},
	}
	for _, tc := range cases {
		if got := glide.ParseColor(tc.in).Formatted(); got != tc.want {
			t.Errorf("ParseColor(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseDimension(t *testing.T) {
	if v, ok := glide.ParseDimension(200, 100, 2, "50"); !ok || v != 100 {
		t.Fatalf("numeric*dpr = (%v, %v), want (100, true)", v, ok)
	}
	if v, ok := glide.ParseDimension(200, 100, 2, "25w"); !ok || v != 50 {
		t.Fatalf("25w = (%v, %v), want (50, true)", v, ok)
	}
	if v, ok := glide.ParseDimension(200, 100, 2, "50h"); !ok || v != 50 {
		t.Fatalf("50h = (%v, %v), want (50, true)", v, ok)
	}
	if _, ok := glide.ParseDimension(200, 100, 1, "101w"); ok {
		t.Fatal("101w should be rejected")
	}
}
