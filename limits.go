package glide

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/bowerbird-si/laravel-go-image"
)

// Default resource limit values enforced before decoding and during manipulation.
const (
	DefaultMaxInputBytes          int64   = 32 << 20   // 32 MiB
	DefaultMaxOutputBytes         int64   = 64 << 20   // 64 MiB
	DefaultMaxDimension           int     = 8192       // 8192 px per axis
	DefaultMaxPixels              uint64  = 24_000_000 // 24 megapixels
	DefaultMaxFrames              int     = 512
	DefaultMaxDPR                 float64 = 8.0
	DefaultMaxBlur                int     = 32
	DefaultMaxCropZoom            float64 = 10.0
	DefaultMaxWatermarkInputBytes int64   = 8 << 20    // 8 MiB
	DefaultMaxWatermarkDimension  int     = 4096       // 4096 px per axis
	DefaultMaxWatermarkPixels     uint64  = 16_000_000 // 16 megapixels
)

// DefaultMaxConcurrentRenders returns the default cold-render concurrency bound.
func DefaultMaxConcurrentRenders() int {
	return max(4, runtime.NumCPU())
}

// Limits caps untrusted image inputs, encoded outputs, requested output sizes,
// DPR, blur passes, crop zoom factors, watermark dimensions, and render concurrency.
type Limits struct {
	// MaxInputBytes bounds compressed source bytes read from storage.
	MaxInputBytes int64
	// MaxOutputBytes bounds encoded cache bytes written to and served from storage.
	MaxOutputBytes int64
	// MaxDimension bounds either width or height for source and output images.
	MaxDimension int
	// MaxPixels bounds width * height across frames for source and output images.
	MaxPixels uint64
	// MaxFrames bounds animation frame count.
	MaxFrames int
	// MaxDPR bounds the accepted device pixel ratio (at most 8.0).
	MaxDPR float64
	// MaxBlur bounds the effective blur passes applied (default 32).
	MaxBlur int
	// MaxCropZoom bounds focal-point crop zoom (fit=crop-x-y-zoom).
	MaxCropZoom float64
	// MaxWatermarkInputBytes bounds compressed watermark bytes read from storage.
	MaxWatermarkInputBytes int64
	// MaxWatermarkDimension bounds either watermark axis.
	MaxWatermarkDimension int
	// MaxWatermarkPixels bounds watermark width * height.
	MaxWatermarkPixels uint64
	// MaxConcurrentRenders bounds simultaneous cold image transforms across requests.
	MaxConcurrentRenders int
}

// DefaultLimits returns conservative resource limits for untrusted HTTP requests.
func DefaultLimits() Limits {
	return Limits{
		MaxInputBytes:          DefaultMaxInputBytes,
		MaxOutputBytes:         DefaultMaxOutputBytes,
		MaxDimension:           DefaultMaxDimension,
		MaxPixels:              DefaultMaxPixels,
		MaxFrames:              DefaultMaxFrames,
		MaxDPR:                 DefaultMaxDPR,
		MaxBlur:                DefaultMaxBlur,
		MaxCropZoom:            DefaultMaxCropZoom,
		MaxWatermarkInputBytes: DefaultMaxWatermarkInputBytes,
		MaxWatermarkDimension:  DefaultMaxWatermarkDimension,
		MaxWatermarkPixels:     DefaultMaxWatermarkPixels,
		MaxConcurrentRenders:   DefaultMaxConcurrentRenders(),
	}
}

// normalize fills zero fields with defaults so callers can specify partial overrides.
func (l Limits) normalize() Limits {
	d := DefaultLimits()
	if l.MaxInputBytes == 0 {
		l.MaxInputBytes = d.MaxInputBytes
	}
	if l.MaxOutputBytes == 0 {
		l.MaxOutputBytes = d.MaxOutputBytes
	}
	if l.MaxDimension == 0 {
		l.MaxDimension = d.MaxDimension
	}
	if l.MaxPixels == 0 {
		l.MaxPixels = d.MaxPixels
	}
	if l.MaxFrames == 0 {
		l.MaxFrames = d.MaxFrames
	}
	if l.MaxDPR == 0 {
		l.MaxDPR = d.MaxDPR
	}
	if l.MaxBlur == 0 {
		l.MaxBlur = d.MaxBlur
	}
	if l.MaxCropZoom == 0 {
		l.MaxCropZoom = d.MaxCropZoom
	}
	if l.MaxWatermarkInputBytes == 0 {
		l.MaxWatermarkInputBytes = d.MaxWatermarkInputBytes
	}
	if l.MaxWatermarkDimension == 0 {
		l.MaxWatermarkDimension = d.MaxWatermarkDimension
	}
	if l.MaxWatermarkPixels == 0 {
		l.MaxWatermarkPixels = d.MaxWatermarkPixels
	}
	if l.MaxConcurrentRenders == 0 {
		l.MaxConcurrentRenders = d.MaxConcurrentRenders
	}
	return l
}

// Validate checks that every limit field is positive and sane.
func (l Limits) Validate() error {
	switch {
	case l.MaxInputBytes <= 0:
		return fmt.Errorf("%w: MaxInputBytes must be positive", ErrInvalidConfig)
	case l.MaxOutputBytes <= 0:
		return fmt.Errorf("%w: MaxOutputBytes must be positive", ErrInvalidConfig)
	case l.MaxDimension <= 0:
		return fmt.Errorf("%w: MaxDimension must be positive", ErrInvalidConfig)
	case l.MaxPixels == 0:
		return fmt.Errorf("%w: MaxPixels must be positive", ErrInvalidConfig)
	case l.MaxFrames <= 0:
		return fmt.Errorf("%w: MaxFrames must be positive", ErrInvalidConfig)
	case l.MaxDPR <= 0 || math.IsNaN(l.MaxDPR) || math.IsInf(l.MaxDPR, 0) || l.MaxDPR > 8.0:
		return fmt.Errorf("%w: MaxDPR must be within (0, 8]", ErrInvalidConfig)
	case l.MaxBlur <= 0 || l.MaxBlur > 100:
		return fmt.Errorf("%w: MaxBlur must be within [1, 100]", ErrInvalidConfig)
	case l.MaxCropZoom < 1.0 || math.IsNaN(l.MaxCropZoom) || math.IsInf(l.MaxCropZoom, 0) || l.MaxCropZoom > 100.0:
		return fmt.Errorf("%w: MaxCropZoom must be within [1, 100]", ErrInvalidConfig)
	case l.MaxWatermarkInputBytes <= 0:
		return fmt.Errorf("%w: MaxWatermarkInputBytes must be positive", ErrInvalidConfig)
	case l.MaxWatermarkDimension <= 0:
		return fmt.Errorf("%w: MaxWatermarkDimension must be positive", ErrInvalidConfig)
	case l.MaxWatermarkPixels == 0:
		return fmt.Errorf("%w: MaxWatermarkPixels must be positive", ErrInvalidConfig)
	case l.MaxConcurrentRenders <= 0:
		return fmt.Errorf("%w: MaxConcurrentRenders must be positive", ErrInvalidConfig)
	}
	return nil
}

// ImageOptions builds laravel-go-image manager options matching these source limits.
func (l Limits) ImageOptions() image.Options {
	opts := image.DefaultOptions()
	opts.MaxInputBytes = l.MaxInputBytes
	opts.MaxDimension = l.MaxDimension
	opts.MaxPixels = l.MaxPixels
	opts.MaxFrames = l.MaxFrames
	return opts
}

// WatermarkImageOptions builds laravel-go-image manager options matching watermark limits.
func (l Limits) WatermarkImageOptions() image.Options {
	opts := image.DefaultOptions()
	opts.MaxInputBytes = l.MaxWatermarkInputBytes
	opts.MaxDimension = l.MaxWatermarkDimension
	opts.MaxPixels = l.MaxWatermarkPixels
	opts.MaxFrames = 1
	return opts
}

// CheckDimensions validates that w and h are positive and within MaxDimension and MaxPixels.
func (l Limits) CheckDimensions(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: non-positive dimensions %dx%d", ErrLimitExceeded, w, h)
	}
	if w > l.MaxDimension || h > l.MaxDimension {
		return fmt.Errorf("%w: dimensions %dx%d exceed max dimension %d", ErrLimitExceeded, w, h, l.MaxDimension)
	}
	pixels := uint64(w) * uint64(h)
	if pixels > l.MaxPixels {
		return fmt.Errorf("%w: pixel count %d exceeds max pixels %d", ErrLimitExceeded, pixels, l.MaxPixels)
	}
	return nil
}

// CheckWatermarkDimensions validates watermark dimensions against watermark limits.
func (l Limits) CheckWatermarkDimensions(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: non-positive watermark dimensions %dx%d", ErrLimitExceeded, w, h)
	}
	if w > l.MaxWatermarkDimension || h > l.MaxWatermarkDimension {
		return fmt.Errorf("%w: watermark dimensions %dx%d exceed max %d", ErrLimitExceeded, w, h, l.MaxWatermarkDimension)
	}
	pixels := uint64(w) * uint64(h)
	if pixels > l.MaxWatermarkPixels {
		return fmt.Errorf("%w: watermark pixels %d exceed max %d", ErrLimitExceeded, pixels, l.MaxWatermarkPixels)
	}
	return nil
}

// ValidateParams enforces format, size, DPR, crop-zoom, border, and watermark
// resource caps BEFORE reading or decoding any image bytes.
func (l Limits) ValidateParams(params Params, maxImageSize int) error {
	// Validate fm parameter early before touching source or cache filesystems.
	if fm := strings.ToLower(strings.TrimSpace(params["fm"])); fm != "" {
		if _, ok := supportedFormats[fm]; !ok {
			return fmt.Errorf("%w: %q", ErrInvalidFormat, fm)
		}
	}

	// Reject overflowing numeric w or h values early (including scientific notation).
	w, hasW, wOver := parsePHPInt(params["w"])
	if wOver {
		return fmt.Errorf("%w: width exceeds numeric bounds", ErrLimitExceeded)
	}
	if w <= 0 {
		hasW = false
	}
	h, hasH, hOver := parsePHPInt(params["h"])
	if hOver {
		return fmt.Errorf("%w: height exceeds numeric bounds", ErrLimitExceeded)
	}
	if h <= 0 {
		hasH = false
	}

	// Resolve DPR with configured cap.
	dpr := 1.0
	if rawDPR, ok := params["dpr"]; ok && rawDPR != "" {
		if v, ok := parsePHPNumeric(rawDPR); ok && v > 0 && v <= 8.0 {
			if v > l.MaxDPR {
				return fmt.Errorf("%w: dpr %g exceeds max dpr %g", ErrLimitExceeded, v, l.MaxDPR)
			}
			dpr = v
		}
	}

	// Validate explicit w / h before decode (taking maxImageSize into account when both are set).
	if hasW || hasH {
		ew := float64(w) * dpr
		eh := float64(h) * dpr
		if hasW && hasH {
			if ew > 1e9 || eh > 1e9 {
				return fmt.Errorf("%w: requested dimensions exceed numeric bounds", ErrLimitExceeded)
			}
			rw, rh := phpRound(ew), phpRound(eh)
			if maxImageSize > 0 {
				rw, rh = limitDimensions(rw, rh, maxImageSize)
			}
			if err := l.CheckDimensions(rw, rh); err != nil {
				return err
			}
		} else {
			dim := ew
			if hasH {
				dim = eh
			}
			if maxImageSize <= 0 && dim > float64(l.MaxDimension) {
				return fmt.Errorf("%w: requested dimension exceeds max dimension %d", ErrLimitExceeded, l.MaxDimension)
			}
		}
	}

	// Validate focal-point crop zoom before decode.
	if fit := params["fit"]; fit != "" {
		if _, _, zoom, ok := parseFocalCrop(fit); ok {
			if zoom > l.MaxCropZoom {
				return fmt.Errorf("%w: crop zoom %g exceeds max zoom %g", ErrLimitExceeded, zoom, l.MaxCropZoom)
			}
		}
	}

	// Validate explicit numeric watermark dimensions before decode.
	if mw, ok := parseNumericPositive(params["markw"]); ok {
		scaled := mw * dpr
		if scaled > float64(l.MaxWatermarkDimension) {
			return fmt.Errorf("%w: markw %g exceeds max watermark dimension %d", ErrLimitExceeded, scaled, l.MaxWatermarkDimension)
		}
		if mh, ok := parseNumericPositive(params["markh"]); ok {
			scaledH := mh * dpr
			if scaledH > float64(l.MaxWatermarkDimension) {
				return fmt.Errorf("%w: markh %g exceeds max watermark dimension %d", ErrLimitExceeded, scaledH, l.MaxWatermarkDimension)
			}
			if uint64(phpRound(scaled))*uint64(phpRound(scaledH)) > l.MaxWatermarkPixels {
				return fmt.Errorf("%w: watermark pixel area exceeds max %d", ErrLimitExceeded, l.MaxWatermarkPixels)
			}
		}
	} else if mh, ok := parseNumericPositive(params["markh"]); ok {
		scaledH := mh * dpr
		if scaledH > float64(l.MaxWatermarkDimension) {
			return fmt.Errorf("%w: markh %g exceeds max watermark dimension %d", ErrLimitExceeded, scaledH, l.MaxWatermarkDimension)
		}
	}

	// Validate explicit border width before decode.
	if border := params["border"]; border != "" {
		parts := strings.Split(border, ",")
		if bw, ok := parseNumericPositive(parts[0]); ok {
			scaled := bw * dpr
			if scaled*2 > float64(l.MaxDimension) {
				return fmt.Errorf("%w: border width %g exceeds max dimension %d", ErrLimitExceeded, scaled, l.MaxDimension)
			}
		}
	}

	return nil
}

func parsePositiveParamInt(s string) (int, bool) {
	n, ok, over := parsePHPInt(s)
	if !ok || over || n <= 0 {
		return 0, false
	}
	return n, true
}

func parseNumericPositive(s string) (float64, bool) {
	v, ok := parsePHPNumeric(s)
	if !ok || v <= 0 {
		return 0, false
	}
	return v, true
}
