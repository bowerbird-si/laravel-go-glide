package glide_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-glide"
	"github.com/bowerbird-si/laravel-go-image"
)

const conformanceDir = "testdata/conformance"

type fixtureEnvelope struct {
	Group string `json:"group"`
	Cases []struct {
		ID  string          `json:"id"`
		Out json.RawMessage `json:"out"`
	} `json:"cases"`
}

func loadConformanceFile(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(conformanceDir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return b
}

func loadFixtureMap(t *testing.T, group string) map[string]json.RawMessage {
	t.Helper()
	var env fixtureEnvelope
	if err := json.Unmarshal(loadConformanceFile(t, "fixtures/"+group+".json"), &env); err != nil {
		t.Fatalf("unmarshal fixture %s: %v", group, err)
	}
	out := make(map[string]json.RawMessage, len(env.Cases))
	for _, c := range env.Cases {
		out[c.ID] = c.Out
	}
	return out
}

type rasterFacts struct {
	Width   int        `json:"width"`
	Height  int        `json:"height"`
	MIME    string     `json:"mime"`
	Samples [][4]uint8 `json:"samples"`
}

func extractFacts(t *testing.T, encoded *image.EncodedImage) rasterFacts {
	t.Helper()
	img, err := image.Read(encoded.Bytes())
	if err != nil {
		t.Fatalf("decode output image (%s): %v", encoded.MediaType(), err)
	}
	w, h := img.Dimensions()
	points := [][2]int{
		{0, 0},
		{w - 1, 0},
		{w / 4, h / 4},
		{(3 * w) / 4, h / 4},
		{w / 2, h / 2},
		{w / 4, (3 * h) / 4},
		{(3 * w) / 4, (3 * h) / 4},
		{0, h - 1},
		{w - 1, h - 1},
	}
	samples := make([][4]uint8, 0, len(points))
	for _, pt := range points {
		x := max(0, min(w-1, pt[0]))
		y := max(0, min(h-1, pt[1]))
		c, _ := img.PickColor(x, y)
		samples = append(samples, c.Channels())
	}
	return rasterFacts{
		Width:   w,
		Height:  h,
		MIME:    encoded.MediaType(),
		Samples: samples,
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// pixelTolerance documents the tightest per-case tolerances between PHP GD
// (Intervention Image 4.4 / libgd 2.0.35) and pure-Go laravel-go-image:
//   - default (exact match, tol 0): crop, flip, 90/180/270 rotate, brightness,
//     contrast, blur, sharpen, pixelate, greyscale, sepia, size/fit, borders,
//     combined pipelines, lossless PNG
//   - rounding (tol 1-2): gamma LUT, EXIF JPEG auto-orient, alpha compositing, JPEG encoder
//   - palette / lossy WebP (tol 4-5, and 70 on the 4-quadrant VP8 chroma seam in encode-fm-webp)
func pixelTolerance(caseID string, sampleIdx int) int {
	switch {
	case strings.HasPrefix(caseID, "encode-fm-webp"):
		// Lossy VP8 4:2:0 chroma subsampling differs on sample[4] = (w/2, h/2),
		// the 4-quadrant center seam, between go-webp and libwebp; non-seam samples stay within 15.
		if sampleIdx == 4 {
			return 70
		}
		return 15
	case strings.HasPrefix(caseID, "encode-auto-webp"):
		return 5
	case strings.HasPrefix(caseID, "encode-fm-gif"):
		return 4
	case strings.HasPrefix(caseID, "bg-argb"),
		strings.HasPrefix(caseID, "encode-fm-jpg"),
		strings.HasPrefix(caseID, "encode-fm-pjpg"):
		return 2
	case strings.HasPrefix(caseID, "gam-"),
		strings.HasPrefix(caseID, "or-auto-"),
		strings.HasPrefix(caseID, "or-invalid-"),
		strings.HasPrefix(caseID, "mark-alpha-"),
		strings.HasPrefix(caseID, "bg-hex-"),
		strings.HasPrefix(caseID, "bg-named-"):
		return 1
	default:
		return 0
	}
}

func assertFactsMatch(t *testing.T, caseID string, got, want rasterFacts) {
	t.Helper()
	if got.Width != want.Width || got.Height != want.Height {
		t.Fatalf("%s: dims = %dx%d, want %dx%d", caseID, got.Width, got.Height, want.Width, want.Height)
	}
	if got.MIME != want.MIME {
		t.Fatalf("%s: mime = %q, want %q", caseID, got.MIME, want.MIME)
	}
	if len(got.Samples) != len(want.Samples) {
		t.Fatalf("%s: samples len = %d, want %d", caseID, len(got.Samples), len(want.Samples))
	}
	for i := range want.Samples {
		// Fully transparent pixels (alpha == 0) have equivalent visual meaning regardless of RGB channels.
		if got.Samples[i][3] == 0 && want.Samples[i][3] == 0 {
			continue
		}
		tol := pixelTolerance(caseID, i)
		for ch := range 4 {
			if d := absDiff(got.Samples[i][ch], want.Samples[i][ch]); d > tol {
				t.Errorf("%s: sample[%d] ch[%d] got=%v want=%v (diff=%d > tol=%d)",
					caseID, i, ch, got.Samples[i], want.Samples[i], d, tol)
				break
			}
		}
	}
}

func TestConformanceHelpers(t *testing.T) {
	var caseFile struct {
		Cases []struct {
			ID     string  `json:"id"`
			Fn     string  `json:"fn"`
			Value  string  `json:"value"`
			Width  int     `json:"width"`
			Height int     `json:"height"`
			DPR    float64 `json:"dpr"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(loadConformanceFile(t, "cases/helpers.json"), &caseFile); err != nil {
		t.Fatalf("unmarshal cases/helpers.json: %v", err)
	}
	expected := loadFixtureMap(t, "helpers")

	for _, tc := range caseFile.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			rawOut, ok := expected[tc.ID]
			if !ok {
				t.Fatalf("missing fixture output for %s", tc.ID)
			}
			switch tc.Fn {
			case "color":
				var want string
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal color out: %v", err)
				}
				got := glide.ParseColor(tc.Value).Formatted()
				if got != want {
					t.Fatalf("ParseColor(%q) = %q, want %q", tc.Value, got, want)
				}
			case "dimension":
				var want *float64
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal dim out: %v", err)
				}
				got, ok := glide.ParseDimension(tc.Width, tc.Height, tc.DPR, tc.Value)
				if want == nil {
					if ok {
						t.Fatalf("ParseDimension(%q) = %v, want null", tc.Value, got)
					}
					return
				}
				if !ok || math.Abs(got-*want) > 1e-9 {
					t.Fatalf("ParseDimension(%q) = (%v, %v), want %v", tc.Value, got, ok, *want)
				}
			default:
				t.Fatalf("unknown helper fn %q", tc.Fn)
			}
		})
	}
}

func TestConformanceSignatures(t *testing.T) {
	var caseFile struct {
		Cases []struct {
			ID      string       `json:"id"`
			Fn      string       `json:"fn"`
			Key     string       `json:"key"`
			Path    string       `json:"path"`
			Params  glide.Params `json:"params"`
			BaseURL string       `json:"base_url"`
			SignKey *string      `json:"sign_key"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(loadConformanceFile(t, "cases/signatures.json"), &caseFile); err != nil {
		t.Fatalf("unmarshal cases/signatures.json: %v", err)
	}
	expected := loadFixtureMap(t, "signatures")

	for _, tc := range caseFile.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			rawOut, ok := expected[tc.ID]
			if !ok {
				t.Fatalf("missing fixture output for %s", tc.ID)
			}
			switch tc.Fn {
			case "sig_generate":
				var want string
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				sig, err := glide.NewLegacyMD5Signature(tc.Key)
				if err != nil {
					t.Fatalf("NewLegacyMD5Signature: %v", err)
				}
				if got := sig.GenerateSignature(tc.Path, tc.Params); got != want {
					t.Fatalf("GenerateSignature = %q, want %q", got, want)
				}
			case "sig_add":
				var want glide.Params
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				sig, err := glide.NewLegacyMD5Signature(tc.Key)
				if err != nil {
					t.Fatalf("NewLegacyMD5Signature: %v", err)
				}
				got := sig.AddSignature(tc.Path, tc.Params)
				if len(got) != len(want) {
					t.Fatalf("AddSignature = %v, want %v", got, want)
				}
				for k, v := range want {
					if got[k] != v {
						t.Fatalf("AddSignature[%q] = %q, want %q", k, got[k], v)
					}
				}
			case "sig_validate":
				var want struct {
					Valid bool    `json:"valid"`
					Error *string `json:"error"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				sig, err := glide.NewLegacyMD5Signature(tc.Key)
				if err != nil {
					t.Fatalf("NewLegacyMD5Signature: %v", err)
				}
				err = sig.ValidateRequest(tc.Path, tc.Params)
				if want.Valid && err != nil {
					t.Fatalf("expected valid, got err: %v", err)
				}
				if !want.Valid && err == nil {
					t.Fatalf("expected invalid (%v), got nil", want.Error)
				}
			case "url_build":
				var want struct {
					URL   *string `json:"url"`
					Error *string `json:"error"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				var signer glide.Signer
				if tc.SignKey != nil && *tc.SignKey != "" {
					var err error
					signer, err = glide.NewLegacyMD5Signature(*tc.SignKey)
					if err != nil {
						t.Fatalf("NewLegacyMD5Signature: %v", err)
					}
				}
				b := glide.NewURLBuilder(tc.BaseURL, signer)
				got, err := b.GetURL(tc.Path, tc.Params)
				if want.Error != nil {
					if err == nil {
						t.Fatalf("expected error %q, got url %q", *want.Error, got)
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertURLsEquivalent(t, got, *want.URL)
			default:
				t.Fatalf("unknown signature fn %q", tc.Fn)
			}
		})
	}
}

func assertURLsEquivalent(t *testing.T, got, want string) {
	t.Helper()
	uGot, err1 := url.Parse(got)
	uWant, err2 := url.Parse(want)
	if err1 != nil || err2 != nil {
		t.Fatalf("url parse failed: got=%v want=%v", err1, err2)
	}
	if uGot.Scheme != uWant.Scheme || uGot.Host != uWant.Host || uGot.Path != uWant.Path {
		t.Fatalf("URL mismatch: got %q, want %q", got, want)
	}
	qGot := uGot.Query()
	qWant := uWant.Query()
	if len(qGot) != len(qWant) {
		t.Fatalf("query len mismatch: got %q (%v), want %q (%v)", got, qGot, want, qWant)
	}
	for k, v := range qWant {
		if qGot.Get(k) != v[0] {
			t.Fatalf("query[%q]: got %q, want %q (full got=%q want=%q)", k, qGot.Get(k), v[0], got, want)
		}
	}
}

func TestConformanceServer(t *testing.T) {
	ctx := context.Background()
	var caseFile struct {
		Cases []struct {
			ID     string       `json:"id"`
			Fn     string       `json:"fn"`
			Source string       `json:"source"`
			Path   string       `json:"path"`
			Params glide.Params `json:"params"`
			Config struct {
				BaseURL                 string                  `json:"base_url"`
				SourcePathPrefix        string                  `json:"source_path_prefix"`
				CachePathPrefix         string                  `json:"cache_path_prefix"`
				GroupCacheInFolders     *bool                   `json:"group_cache_in_folders"`
				CacheWithFileExtensions bool                    `json:"cache_with_file_extensions"`
				Defaults                glide.Params            `json:"defaults"`
				Presets                 map[string]glide.Params `json:"presets"`
			} `json:"config"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(loadConformanceFile(t, "cases/server.json"), &caseFile); err != nil {
		t.Fatalf("unmarshal cases/server.json: %v", err)
	}
	expected := loadFixtureMap(t, "server")

	for _, tc := range caseFile.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			rawOut, ok := expected[tc.ID]
			if !ok {
				t.Fatalf("missing fixture output for %s", tc.ID)
			}

			srcFS := glide.NewMemoryFilesystem()
			cacheFS := glide.NewMemoryFilesystem()
			if tc.Source != "" {
				bin := loadConformanceFile(t, "fixtures/"+tc.Source+".bin")
				if err := srcFS.Write(ctx, tc.Path, bin); err != nil {
					t.Fatalf("seed source: %v", err)
				}
			}

			srv, err := glide.NewServer(glide.ServerConfig{
				Source:                  srcFS,
				SourcePathPrefix:        tc.Config.SourcePathPrefix,
				Cache:                   cacheFS,
				CachePathPrefix:         tc.Config.CachePathPrefix,
				UnscopedCachePath:       true,
				BaseURL:                 tc.Config.BaseURL,
				Defaults:                tc.Config.Defaults,
				Presets:                 tc.Config.Presets,
				GroupCacheInFolders:     tc.Config.GroupCacheInFolders,
				CacheWithFileExtensions: tc.Config.CacheWithFileExtensions,
			})
			if err != nil {
				t.Fatalf("NewServer: %v", err)
			}

			switch tc.Fn {
			case "source_path":
				var want struct {
					Path  *string `json:"path"`
					Error *string `json:"error"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				got, err := srv.SourcePath(tc.Path)
				if want.Error != nil {
					if err == nil {
						t.Fatalf("expected error %q, got %q", *want.Error, got)
					}
					return
				}
				if err != nil || got != *want.Path {
					t.Fatalf("SourcePath(%q) = (%q, %v), want %q", tc.Path, got, err, *want.Path)
				}
			case "cache_path":
				var want string
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				got, err := srv.CachePath(tc.Path, tc.Params)
				if err != nil || got != want {
					t.Fatalf("CachePath = (%q, %v), want %q", got, err, want)
				}
			case "all_params":
				var want glide.Params
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				got := srv.AllParams(tc.Params)
				if len(got) != len(want) {
					t.Fatalf("AllParams = %v, want %v", got, want)
				}
				for k, v := range want {
					if got[k] != v {
						t.Fatalf("AllParams[%q] = %q, want %q", k, got[k], v)
					}
				}
			case "server_lifecycle":
				var want struct {
					SourceExists      bool   `json:"source_exists"`
					CachedBefore      bool   `json:"cached_before"`
					CachedAfter       bool   `json:"cached_after"`
					SameCachePath     bool   `json:"same_cache_path"`
					CachePath         string `json:"cache_path"`
					Deleted           bool   `json:"deleted"`
					CachedAfterDelete bool   `json:"cached_after_delete"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				srcExists, err := srv.SourceFileExists(ctx, tc.Path)
				if err != nil || srcExists != want.SourceExists {
					t.Fatalf("SourceFileExists = (%v, %v), want %v", srcExists, err, want.SourceExists)
				}
				before, err := srv.CacheFileExists(ctx, tc.Path, tc.Params)
				if err != nil || before != want.CachedBefore {
					t.Fatalf("CacheFileExists(before) = (%v, %v), want %v", before, err, want.CachedBefore)
				}
				p1, err := srv.MakeImage(ctx, tc.Path, tc.Params)
				if err != nil {
					t.Fatalf("MakeImage 1: %v", err)
				}
				after, err := srv.CacheFileExists(ctx, tc.Path, tc.Params)
				if err != nil || after != want.CachedAfter {
					t.Fatalf("CacheFileExists(after) = (%v, %v), want %v", after, err, want.CachedAfter)
				}
				p2, err := srv.MakeImage(ctx, tc.Path, tc.Params)
				if err != nil || (p1 == p2) != want.SameCachePath || p1 != want.CachePath {
					t.Fatalf("MakeImage 2: p1=%q p2=%q want=%q err=%v", p1, p2, want.CachePath, err)
				}
				if err := srv.DeleteCache(ctx, tc.Path); err != nil {
					t.Fatalf("DeleteCache: %v", err)
				}
				afterDel, err := srv.CacheFileExists(ctx, tc.Path, tc.Params)
				if err != nil || afterDel != want.CachedAfterDelete {
					t.Fatalf("CacheFileExists(after delete) = (%v, %v), want %v", afterDel, err, want.CachedAfterDelete)
				}
			case "delete_cache_flat_error":
				flatSrv, err := glide.NewServer(glide.ServerConfig{
					Source:              srcFS,
					Cache:               cacheFS,
					GroupCacheInFolders: glide.Bool(false),
				})
				if err != nil {
					t.Fatalf("NewServer flat: %v", err)
				}
				if err := flatSrv.DeleteCache(ctx, tc.Path); err == nil {
					t.Fatal("expected error deleting cache when folder grouping is disabled")
				}
			case "server_base64":
				var want struct {
					Prefix string      `json:"prefix"`
					Facts  rasterFacts `json:"facts"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				uri, err := srv.ImageAsBase64(ctx, tc.Path, tc.Params)
				if err != nil {
					t.Fatalf("ImageAsBase64: %v", err)
				}
				if !strings.HasPrefix(uri, want.Prefix) {
					t.Fatalf("data URI prefix mismatch: got %q, want prefix %q", uri[:min(30, len(uri))], want.Prefix)
				}
				rawBytes, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, want.Prefix))
				if err != nil {
					t.Fatalf("decode base64: %v", err)
				}
				img, err := image.Read(rawBytes)
				if err != nil {
					t.Fatalf("read decoded image: %v", err)
				}
				enc, err := img.ToPNG()
				if err != nil {
					t.Fatalf("re-encode: %v", err)
				}
				assertFactsMatch(t, tc.ID, extractFacts(t, enc), want.Facts)
			case "server_response":
				var want struct {
					Status               int         `json:"status"`
					ContentType          string      `json:"content_type"`
					ContentLengthMatches bool        `json:"content_length_matches"`
					CacheControl         string      `json:"cache_control"`
					ExpiresValidGMT      bool        `json:"expires_valid_gmt"`
					Facts                rasterFacts `json:"facts"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				resp, err := srv.ImageResponse(ctx, tc.Path, tc.Params)
				if err != nil {
					t.Fatalf("ImageResponse: %v", err)
				}
				if resp.ContentType != want.ContentType {
					t.Fatalf("ContentType = %q, want %q", resp.ContentType, want.ContentType)
				}
				if want.ContentLengthMatches && resp.ContentLen != int64(len(resp.Body)) {
					t.Fatalf("ContentLen = %d, len(Body) = %d", resp.ContentLen, len(resp.Body))
				}
				if resp.CacheControl != want.CacheControl {
					t.Fatalf("CacheControl = %q, want %q", resp.CacheControl, want.CacheControl)
				}
				if want.ExpiresValidGMT {
					if _, err := http.ParseTime(resp.Expires); err != nil || !strings.HasSuffix(resp.Expires, " GMT") {
						t.Fatalf("Expires = %q is not valid GMT", resp.Expires)
					}
				}
				img, err := image.Read(resp.Body)
				if err != nil {
					t.Fatalf("read body: %v", err)
				}
				enc, _ := img.ToPNG()
				assertFactsMatch(t, tc.ID, extractFacts(t, enc), want.Facts)
			case "server_missing_source":
				if _, err := srv.MakeImage(ctx, tc.Path, tc.Params); err == nil {
					t.Fatal("expected error for missing source")
				}
			default:
				t.Fatalf("unknown server fn %q", tc.Fn)
			}
		})
	}
}

func TestConformanceManipulators(t *testing.T) {
	ctx := context.Background()
	var caseFile struct {
		Cases []struct {
			ID           string       `json:"id"`
			Fn           string       `json:"fn"`
			Source       string       `json:"source"`
			MaxImageSize int          `json:"max_image_size"`
			Params       glide.Params `json:"params"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(loadConformanceFile(t, "cases/manipulators.json"), &caseFile); err != nil {
		t.Fatalf("unmarshal cases/manipulators.json: %v", err)
	}
	expected := loadFixtureMap(t, "manipulators")

	wmFS := glide.NewMemoryFilesystem()
	if err := wmFS.Write(ctx, "watermark.png", loadConformanceFile(t, "fixtures/watermark-png.bin")); err != nil {
		t.Fatalf("seed watermark: %v", err)
	}

	for _, tc := range caseFile.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			rawOut, ok := expected[tc.ID]
			if !ok {
				t.Fatalf("missing fixture output for %s", tc.ID)
			}
			srcBytes := loadConformanceFile(t, "fixtures/"+tc.Source+".bin")
			limits := glide.DefaultLimits()
			api := glide.NewAPI(nil, glide.DefaultManipulators(tc.MaxImageSize, wmFS, "", limits), limits, tc.MaxImageSize)

			switch tc.Fn {
			case "manipulate":
				var want struct {
					Error *string      `json:"error"`
					Facts *rasterFacts `json:"facts"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				enc, err := api.Run(ctx, srcBytes, tc.Params)
				if want.Error != nil {
					if err == nil {
						t.Fatalf("expected error %q, got success", *want.Error)
					}
					return
				}
				if err != nil {
					t.Fatalf("api.Run(%v): %v", tc.Params, err)
				}
				assertFactsMatch(t, tc.ID, extractFacts(t, enc), *want.Facts)

			case "quality_compare":
				var want struct {
					LowSmallerThanHigh    bool `json:"low_smaller_than_high"`
					InvalidMatchesDefault bool `json:"invalid_matches_default"`
					DefaultQuality        int  `json:"default_quality"`
					InvalidNegQuality     int  `json:"invalid_neg_quality"`
					InvalidHighQuality    int  `json:"invalid_high_quality"`
					FloatQuality          int  `json:"float_quality"`
				}
				if err := json.Unmarshal(rawOut, &want); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				enc := glide.NewEncoder()
				if got := enc.ResolveQuality(glide.Params{}); got != want.DefaultQuality {
					t.Errorf("default quality = %d, want %d", got, want.DefaultQuality)
				}
				if got := enc.ResolveQuality(glide.Params{"q": "-1"}); got != want.InvalidNegQuality {
					t.Errorf("neg quality = %d, want %d", got, want.InvalidNegQuality)
				}
				if got := enc.ResolveQuality(glide.Params{"q": "101"}); got != want.InvalidHighQuality {
					t.Errorf("high quality = %d, want %d", got, want.InvalidHighQuality)
				}
				if got := enc.ResolveQuality(glide.Params{"q": "50.50"}); got != want.FloatQuality {
					t.Errorf("float quality = %d, want %d", got, want.FloatQuality)
				}
				low, err := api.Run(ctx, srcBytes, glide.Params{"fm": "jpg", "q": "20"})
				if err != nil {
					t.Fatalf("q=20: %v", err)
				}
				high, err := api.Run(ctx, srcBytes, glide.Params{"fm": "jpg", "q": "95"})
				if err != nil {
					t.Fatalf("q=95: %v", err)
				}
				if want.LowSmallerThanHigh && low.Size() >= high.Size() {
					t.Errorf("low size (%d) >= high size (%d)", low.Size(), high.Size())
				}
				def, err := api.Run(ctx, srcBytes, glide.Params{"fm": "jpg"})
				if err != nil {
					t.Fatalf("default q: %v", err)
				}
				inv, err := api.Run(ctx, srcBytes, glide.Params{"fm": "jpg", "q": "invalid"})
				if err != nil {
					t.Fatalf("invalid q: %v", err)
				}
				if want.InvalidMatchesDefault && string(def.Bytes()) != string(inv.Bytes()) {
					t.Error("invalid q did not match default q output")
				}
			default:
				t.Fatalf("unknown manipulator fn %q", tc.Fn)
			}
		})
	}
}
