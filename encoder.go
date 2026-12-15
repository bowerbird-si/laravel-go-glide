package glide

import (
	"fmt"
	"maps"
	"strings"

	"github.com/bowerbird-si/laravel-go-image"
)

// DefaultQuality is PHP League\Glide\Api\Encoder's default output quality (85).
const DefaultQuality = 85

var supportedFormats = map[string]string{
	"avif": "image/avif",
	"gif":  "image/gif",
	"jpg":  "image/jpeg",
	"pjpg": "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"tiff": "image/tiff",
	"heic": "image/heic",
	"jxl":  "image/jxl",
}

// SupportedFormats returns a copy of Glide's format-to-MIME map,
// corresponding to PHP League\Glide\Api\Encoder::supportedFormats.
func SupportedFormats() map[string]string {
	return maps.Clone(supportedFormats)
}

// Encoder converts a manipulated image to its output binary format,
// corresponding to PHP League\Glide\Api\Encoder.
type Encoder struct{}

// NewEncoder creates an Encoder instance.
func NewEncoder() *Encoder {
	return &Encoder{}
}

// ResolveFormat determines the output format from params["fm"] or the image's
// source format (falling back to "jpg"), matching PHP Encoder::getFormat.
func (e *Encoder) ResolveFormat(img *image.Image, params Params) (string, error) {
	if fm := strings.ToLower(strings.TrimSpace(params["fm"])); fm != "" {
		if _, ok := supportedFormats[fm]; !ok {
			return "", fmt.Errorf("%w: %q", ErrInvalidFormat, fm)
		}
		return fm, nil
	}

	srcFmt := img.SourceFormat()
	if srcFmt == "" {
		return "jpg", nil
	}
	ext := strings.ToLower(srcFmt.Extension())
	if _, ok := supportedFormats[ext]; ok {
		return ext, nil
	}
	return "jpg", nil
}

// ResolveQuality returns the quality parameter in [0, 100], or DefaultQuality (85)
// when omitted or out of range, matching PHP Encoder::getQuality.
func (e *Encoder) ResolveQuality(params Params) int {
	raw, ok := params["q"]
	if !ok || raw == "" {
		return DefaultQuality
	}
	v, ok := parsePHPNumeric(raw)
	if !ok || v < 0 || v > 100 {
		return DefaultQuality
	}
	return int(v)
}

// Run encodes img according to fm, q, and interlace parameters,
// matching PHP League\Glide\Api\Encoder::run.
func (e *Encoder) Run(img *image.Image, params Params) (*image.EncodedImage, error) {
	format, err := e.ResolveFormat(img, params)
	if err != nil {
		return nil, err
	}
	quality := e.ResolveQuality(params)
	_ = parsePHPBool(params["interlace"])

	// Map Glide quality 0 to 1 so laravel-go-image does not treat 0 as DefaultQuality (75).
	codecQuality := quality
	if codecQuality == 0 {
		codecQuality = 1
	}

	switch format {
	case "jpg", "pjpg":
		// Pure-Go image/jpeg writes baseline JPEG; pjpg and interlace are recorded divergences.
		return img.ToJPEG(codecQuality)
	case "png":
		return img.ToPNG()
	case "gif":
		return img.ToGIF()
	case "webp":
		return img.ToWebP(codecQuality)
	case "tiff":
		return img.ToTIFF()
	case "avif", "heic", "jxl":
		return nil, fmt.Errorf("%w: format %q is not supported by pure-Go codecs", ErrUnsupportedFormat, format)
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidFormat, format)
	}
}
