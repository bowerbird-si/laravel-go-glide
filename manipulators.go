package glide

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/bowerbird-si/laravel-go-image"
)

// Manipulator transforms a decoded image using Glide query parameters,
// corresponding to PHP League\Glide\Manipulators\ManipulatorInterface.
type Manipulator interface {
	// APIParams lists the query parameter names accepted by this manipulator.
	APIParams() []string
	// Run applies the manipulation to img and returns the resulting image.
	Run(ctx context.Context, img *image.Image, params Params) (*image.Image, error)
}

var (
	signedIntRe   = regexp.MustCompile(`^-*[0-9]+$`)
	gammaRe       = regexp.MustCompile(`^[0-9]\.*[0-9]*$`)
	coverFitRe    = regexp.MustCompile(`^(crop|cover)(-(top-left|top|top-right|left|center|right|bottom-left|bottom|bottom-right))?$`)
	focalCropRe   = regexp.MustCompile(`^crop-(\d{1,3})-(\d{1,3})(?:-(\d{1,3}(?:\.\d+)?))?$`)
	watermarkFits = map[string]struct{}{
		"contain": {}, "max": {}, "stretch": {},
		"crop": {}, "crop-top-left": {}, "crop-top": {}, "crop-top-right": {},
		"crop-left": {}, "crop-center": {}, "crop-right": {},
		"crop-bottom-left": {}, "crop-bottom": {}, "crop-bottom-right": {},
	}
	namedCropPositions = map[string][3]float64{
		"crop-top-left":     {0, 0, 1},
		"crop-top":          {50, 0, 1},
		"crop-top-right":    {100, 0, 1},
		"crop-left":         {0, 50, 1},
		"crop-center":       {50, 50, 1},
		"crop-right":        {100, 50, 1},
		"crop-bottom-left":  {0, 100, 1},
		"crop-bottom":       {50, 100, 1},
		"crop-bottom-right": {100, 100, 1},
	}
)

// OrientationManipulator implements PHP League\Glide\Manipulators\Orientation (param: or).
type OrientationManipulator struct{}

// APIParams returns ["or"].
func (m OrientationManipulator) APIParams() []string { return []string{"or"} }

// ResolveOrientation returns "0", "90", "180", "270", or "auto".
func (m OrientationManipulator) ResolveOrientation(params Params) string {
	switch params["or"] {
	case "0", "90", "180", "270":
		return params["or"]
	default:
		return "auto"
	}
}

// Run rotates or EXIF-orients img according to the "or" parameter.
func (m OrientationManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	or := m.ResolveOrientation(params)
	switch or {
	case "auto":
		img.Orient()
		return img, nil
	case "0":
		return img, nil
	case "90":
		// Intervention Image v4 (used by Glide 4.2.1) rotates clockwise; laravel-go-image rotates counterclockwise.
		return img, img.Rotate(270, image.ColorTransparent)
	case "180":
		return img, img.Rotate(180, image.ColorTransparent)
	case "270":
		return img, img.Rotate(90, image.ColorTransparent)
	default:
		return img, nil
	}
}

// CropManipulator implements PHP League\Glide\Manipulators\Crop (param: crop).
type CropManipulator struct{}

// APIParams returns ["crop"].
func (m CropManipulator) APIParams() []string { return []string{"crop"} }

// Run applies explicit pre-resize cropping (crop=w,h,x,y), clamped to image boundaries.
func (m CropManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	raw := params["crop"]
	if raw == "" {
		return img, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return img, nil
	}
	var vals [4]float64
	for i, part := range parts {
		v, ok := parsePHPNumeric(part)
		if !ok {
			return img, nil
		}
		vals[i] = v
	}
	if vals[0] <= 0 || vals[1] <= 0 || vals[2] < 0 || vals[3] < 0 {
		return img, nil
	}
	w, h, x, y := int(vals[0]), int(vals[1]), int(vals[2]), int(vals[3])
	if w <= 0 || h <= 0 || x >= img.Width() || y >= img.Height() {
		return img, nil
	}
	if w > img.Width()-x {
		w = img.Width() - x
	}
	if h > img.Height()-y {
		h = img.Height() - y
	}
	if err := img.Crop(w, h, x, y, image.ColorTransparent, image.AlignTopLeft); err != nil {
		return nil, err
	}
	return img, nil
}

// SizeManipulator implements PHP League\Glide\Manipulators\Size (params: w, h, fit, dpr).
type SizeManipulator struct {
	MaxImageSize int
	Limits       Limits
	ForWatermark bool
}

// APIParams returns ["w", "h", "fit", "dpr"].
func (m SizeManipulator) APIParams() []string { return []string{"w", "h", "fit", "dpr"} }

// ResolveFit returns the normalized fit mode matching PHP Size::getFit.
func (m SizeManipulator) ResolveFit(params Params) string {
	fit := params["fit"]
	switch fit {
	case "contain", "fill", "max", "stretch", "fill-max", "cover":
		return fit
	}
	if coverFitRe.MatchString(fit) {
		return "cover"
	}
	if focalCropRe.MatchString(fit) {
		return "crop"
	}
	return "contain"
}

// ResolveDPR returns the device pixel ratio in (0, 8], defaulting to 1.0.
func (m SizeManipulator) ResolveDPR(params Params) float64 {
	return resolveDPR(params["dpr"], m.Limits.normalize().MaxDPR)
}

func resolveDPR(raw string, maxDPR float64) float64 {
	if raw == "" {
		return 1.0
	}
	v, ok := parsePHPNumeric(raw)
	if !ok || v <= 0 || v > 8.0 || v > maxDPR {
		return 1.0
	}
	return v
}

func parseFocalCrop(fit string) (int, int, float64, bool) {
	m := focalCropRe.FindStringSubmatch(fit)
	if len(m) < 3 {
		return 50, 50, 1.0, false
	}
	x, err1 := strconv.Atoi(m[1])
	y, err2 := strconv.Atoi(m[2])
	zoom := 1.0
	if len(m) > 3 && m[3] != "" {
		var err3 error
		zoom, err3 = strconv.ParseFloat(m[3], 64)
		if err3 != nil {
			return 50, 50, 1.0, false
		}
	}
	if err1 != nil || err2 != nil || x > 100 || y > 100 || zoom <= 0 || zoom > 100 {
		return 50, 50, 1.0, false
	}
	return x, y, zoom, true
}

// ResolveCrop returns focal-point crop percentages and zoom matching PHP Size::getCrop.
func (m SizeManipulator) ResolveCrop(params Params) (int, int, float64) {
	fit := params["fit"]
	if fit == "" {
		return 50, 50, 1.0
	}
	if pos, ok := namedCropPositions[fit]; ok {
		return int(pos[0]), int(pos[1]), pos[2]
	}
	if x, y, z, ok := parseFocalCrop(fit); ok {
		return x, y, z
	}
	return 50, 50, 1.0
}

// Run resizes, fits, or focal-crops img while enforcing MaxImageSize and Limits.
func (m SizeManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	limits := m.Limits.normalize()
	w, hasW := parsePositiveParamInt(params["w"])
	h, hasH := parsePositiveParamInt(params["h"])
	fit := m.ResolveFit(params)
	dpr := resolveDPR(params["dpr"], limits.MaxDPR)

	// Resolve missing dimensions preserving source aspect ratio.
	srcW, srcH := img.Dimensions()
	switch {
	case !hasW && !hasH:
		w, h = srcW, srcH
	case !hasW:
		w = max(1, phpRound(float64(srcW)*float64(h)/float64(srcH)))
	case !hasH:
		h = max(1, phpRound(float64(srcH)*float64(w)/float64(srcW)))
	}

	// Apply DPR.
	w = max(1, phpRound(float64(w)*dpr))
	h = max(1, phpRound(float64(h)*dpr))

	// Apply MaxImageSize proportional scaling.
	if m.MaxImageSize > 0 {
		w, h = limitDimensions(w, h, m.MaxImageSize)
	}

	// Enforce hard security dimension/pixel limits.
	if err := m.checkDims(limits, w, h); err != nil {
		return nil, err
	}

	_, _, zoom := m.ResolveCrop(params)
	if w == srcW && h == srcH && zoom == 1.0 {
		return img, nil
	}

	switch fit {
	case "contain":
		if err := img.Scale(w, h); err != nil {
			return nil, err
		}
	case "max":
		if err := img.ScaleDown(w, h); err != nil {
			return nil, err
		}
	case "fill":
		if err := img.Pad(w, h, image.ColorRGBA(255, 255, 255, 0), image.AlignCenter); err != nil {
			return nil, err
		}
	case "fill-max":
		if err := img.Contain(w, h, image.ColorRGBA(255, 255, 255, 0), image.AlignCenter); err != nil {
			return nil, err
		}
	case "stretch":
		if err := img.Resize(w, h); err != nil {
			return nil, err
		}
	case "cover":
		pos := strings.TrimPrefix(params["fit"], "crop-")
		pos = strings.TrimPrefix(pos, "cover-")
		if pos == "" || pos == "crop" || pos == "cover" {
			pos = "center"
		}
		align, err := image.ParseAlignment(pos)
		if err != nil {
			align = image.AlignCenter
		}
		if err := img.Cover(w, h, align); err != nil {
			return nil, err
		}
	case "crop":
		pctX, pctY, z := m.ResolveCrop(params)
		if z > limits.MaxCropZoom {
			return nil, fmt.Errorf("%w: crop zoom %g exceeds max %g", ErrLimitExceeded, z, limits.MaxCropZoom)
		}
		var resizeW, resizeH float64
		if float64(h) > float64(w)*(float64(srcH)/float64(srcW)) {
			resizeW = float64(h) * (float64(srcW) / float64(srcH))
			resizeH = float64(h)
		} else {
			resizeW = float64(w)
			resizeH = float64(w) * (float64(srcH) / float64(srcW))
		}
		scaledW := max(1, int(math.Ceil(resizeW*z)))
		scaledH := max(1, int(math.Ceil(resizeH*z)))
		if err := m.checkDims(limits, scaledW, scaledH); err != nil {
			return nil, err
		}
		if err := img.Scale(scaledW, scaledH); err != nil {
			return nil, err
		}
		curW, curH := img.Dimensions()
		offsetX := int((float64(curW) * float64(pctX) / 100.0) - (float64(w) / 2.0))
		offsetY := int((float64(curH) * float64(pctY) / 100.0) - (float64(h) / 2.0))
		maxOffsetX := max(0, curW-w)
		maxOffsetY := max(0, curH-h)
		if offsetX < 0 {
			offsetX = 0
		} else if offsetX > maxOffsetX {
			offsetX = maxOffsetX
		}
		if offsetY < 0 {
			offsetY = 0
		} else if offsetY > maxOffsetY {
			offsetY = maxOffsetY
		}
		if err := img.Crop(w, h, offsetX, offsetY, image.ColorRGBA(255, 255, 255, 0), image.AlignTopLeft); err != nil {
			return nil, err
		}
	}

	return img, nil
}

func (m SizeManipulator) checkDims(limits Limits, w, h int) error {
	if m.ForWatermark {
		return limits.CheckWatermarkDimensions(w, h)
	}
	return limits.CheckDimensions(w, h)
}

func limitDimensions(w, h, maxImageSize int) (int, int) {
	if maxImageSize <= 0 || w <= 0 || h <= 0 {
		return w, h
	}
	limit := int64(maxImageSize)
	// Overflow-safe check before multiplying: w*h > limit iff h > limit/w.
	if int64(h) > limit/int64(w) {
		ratio := (float64(w) / float64(limit)) * float64(h)
		factor := math.Sqrt(ratio)
		w = max(1, int(float64(w)/factor))
		h = max(1, int(float64(h)/factor))
		// Guard against rounding or clamping one axis to 1 leaving w*h > maxImageSize.
		if int64(h) > limit/int64(w) {
			if w >= h {
				w = max(1, int(limit/int64(h)))
			} else {
				h = max(1, int(limit/int64(w)))
			}
		}
	}
	return w, h
}

// BrightnessManipulator implements PHP League\Glide\Manipulators\Brightness (param: bri).
type BrightnessManipulator struct{}

// APIParams returns ["bri"].
func (m BrightnessManipulator) APIParams() []string { return []string{"bri"} }

// Run adjusts image brightness for integer values in [-100, 100].
func (m BrightnessManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	raw := params["bri"]
	if raw == "" || !signedIntRe.MatchString(raw) {
		return img, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < -100 || v > 100 {
		return img, nil
	}
	img.Brightness(v)
	return img, nil
}

// ContrastManipulator implements PHP League\Glide\Manipulators\Contrast (param: con).
type ContrastManipulator struct{}

// APIParams returns ["con"].
func (m ContrastManipulator) APIParams() []string { return []string{"con"} }

// Run adjusts image contrast for integer values in [-100, 100].
func (m ContrastManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	raw := params["con"]
	if raw == "" || !signedIntRe.MatchString(raw) {
		return img, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < -100 || v > 100 {
		return img, nil
	}
	img.Contrast(v)
	return img, nil
}

// GammaManipulator implements PHP League\Glide\Manipulators\Gamma (param: gam).
type GammaManipulator struct{}

// APIParams returns ["gam"].
func (m GammaManipulator) APIParams() []string { return []string{"gam"} }

// Run applies gamma correction for values in [0.1, 9.99].
func (m GammaManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	raw := params["gam"]
	if raw == "" || !gammaRe.MatchString(raw) {
		return img, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0.1 || v > 9.99 {
		return img, nil
	}
	if err := img.Gamma(v); err != nil {
		return nil, err
	}
	return img, nil
}

// SharpenManipulator implements PHP League\Glide\Manipulators\Sharpen (param: sharp).
type SharpenManipulator struct{}

// APIParams returns ["sharp"].
func (m SharpenManipulator) APIParams() []string { return []string{"sharp"} }

// Run sharpens img for numeric values in [0, 100].
func (m SharpenManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	v, ok := parsePHPNumeric(params["sharp"])
	if !ok || v < 0 || v > 100 {
		return img, nil
	}
	if int(v) > 0 {
		img.Sharpen(int(v))
	}
	return img, nil
}

// FilterManipulator implements PHP League\Glide\Manipulators\Filter (param: filt).
type FilterManipulator struct{}

// APIParams returns ["filt"].
func (m FilterManipulator) APIParams() []string { return []string{"filt"} }

// Run applies greyscale or sepia filters.
func (m FilterManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	switch params["filt"] {
	case "greyscale":
		img.Greyscale()
	case "sepia":
		img.Greyscale().
			Brightness(-10).
			Contrast(10).
			Colorize(38, 27, 12).
			Brightness(-10).
			Contrast(10)
	}
	return img, nil
}

// FlipManipulator implements PHP League\Glide\Manipulators\Flip (param: flip).
type FlipManipulator struct{}

// APIParams returns ["flip"].
func (m FlipManipulator) APIParams() []string { return []string{"flip"} }

// Run mirrors img horizontally ("h"), vertically ("v"), or both ("both").
func (m FlipManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	switch params["flip"] {
	case "h":
		img.Flop()
	case "v":
		img.Flip()
	case "both":
		img.Flop().Flip()
	}
	return img, nil
}

// BlurManipulator implements PHP League\Glide\Manipulators\Blur (param: blur).
type BlurManipulator struct {
	Limits Limits
}

// APIParams returns ["blur"].
func (m BlurManipulator) APIParams() []string { return []string{"blur"} }

// Run applies Gaussian blur for values in [0, 100], capped at Limits.MaxBlur.
func (m BlurManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	v, ok := parsePHPNumeric(params["blur"])
	if !ok || v < 0 || v > 100 {
		return img, nil
	}
	passes := int(v)
	if passes == 0 {
		return img, nil
	}
	maxBlur := m.Limits.normalize().MaxBlur
	if passes > maxBlur {
		passes = maxBlur
	}
	img.Blur(passes)
	return img, nil
}

// PixelateManipulator implements PHP League\Glide\Manipulators\Pixelate (param: pixel).
type PixelateManipulator struct{}

// APIParams returns ["pixel"].
func (m PixelateManipulator) APIParams() []string { return []string{"pixel"} }

// Run applies block pixelation for numeric values in [0, 1000].
func (m PixelateManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	v, ok := parsePHPNumeric(params["pixel"])
	if !ok || v < 0 || v > 1000 {
		return img, nil
	}
	size := int(v)
	if size <= 1 {
		return img, nil
	}
	if err := img.Pixelate(size); err != nil {
		return nil, err
	}
	return img, nil
}

// WatermarkManipulator implements PHP League\Glide\Manipulators\Watermark
// (params: mark, markw, markh, markx, marky, markpad, markfit, markpos, markalpha, dpr, w, h).
type WatermarkManipulator struct {
	Watermarks           Filesystem
	WatermarksPathPrefix string
	Limits               Limits
}

// APIParams returns the watermark API parameter names matching PHP Watermark::getApiParams.
func (m WatermarkManipulator) APIParams() []string {
	return []string{"mark", "markw", "markh", "markx", "marky", "markpad", "markfit", "markpos", "markalpha", "dpr", "w", "h"}
}

// Run loads a watermark strictly from the configured Watermarks filesystem,
// resizes it within watermark resource limits, and composites it onto img.
func (m WatermarkManipulator) Run(ctx context.Context, img *image.Image, params Params) (*image.Image, error) {
	if m.Watermarks == nil {
		return img, nil
	}
	rawMark := params["mark"]
	if rawMark == "" {
		return img, nil
	}

	markPath, err := CleanRelativePath(rawMark)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid watermark path", ErrInvalidPath)
	}
	if m.WatermarksPathPrefix != "" {
		prefix, err := CleanPrefix(m.WatermarksPathPrefix)
		if err != nil {
			return nil, err
		}
		if prefix != "" {
			markPath = prefix + "/" + markPath
		}
	}

	exists, err := m.Watermarks.FileExists(ctx, markPath)
	if err != nil {
		return nil, fmt.Errorf("%w: check watermark: %v", ErrFilesystem, err)
	}
	if !exists {
		return img, nil
	}

	limits := m.Limits.normalize()
	data, err := m.Watermarks.Read(ctx, markPath, limits.MaxWatermarkInputBytes)
	if err != nil {
		return nil, err
	}

	wmManager := image.NewManager(limits.WatermarkImageOptions())
	wm, err := wmManager.Read(data)
	if err != nil {
		return nil, fmt.Errorf("%w: decode watermark: %v", ErrLimitExceeded, err)
	}

	dpr := resolveDPR(params["dpr"], limits.MaxDPR)
	imgW, imgH := img.Dimensions()

	wmParams := Params{}
	if mw, ok := ParseDimension(imgW, imgH, dpr, params["markw"]); ok {
		wmParams["w"] = strconv.Itoa(max(1, int(mw)))
	}
	if mh, ok := ParseDimension(imgW, imgH, dpr, params["markh"]); ok {
		wmParams["h"] = strconv.Itoa(max(1, int(mh)))
	}
	if fit := params["markfit"]; fit != "" {
		if _, ok := watermarkFits[fit]; ok {
			wmParams["fit"] = fit
		}
	}

	if len(wmParams) > 0 {
		sizer := SizeManipulator{Limits: limits, ForWatermark: true}
		wm, err = sizer.Run(ctx, wm, wmParams)
		if err != nil {
			return nil, err
		}
	}

	var markX, markY float64
	if x, ok := ParseDimension(imgW, imgH, dpr, params["markx"]); ok {
		markX = x
	}
	if y, ok := ParseDimension(imgW, imgH, dpr, params["marky"]); ok {
		markY = y
	}
	if pad, ok := ParseDimension(imgW, imgH, dpr, params["markpad"]); ok {
		markX = pad
		markY = pad
	}

	align := image.AlignBottomRight
	if pos := params["markpos"]; pos != "" {
		if parsed, err := image.ParseAlignment(pos); err == nil {
			align = parsed
		}
	}

	alpha := 100
	if a, ok := parsePHPNumeric(params["markalpha"]); ok && a >= 0 && a <= 100 {
		alpha = int(a)
	}

	img.Place(wm, align, int(markX), int(markY), alpha)
	return img, nil
}

// BackgroundManipulator implements PHP League\Glide\Manipulators\Background (param: bg).
type BackgroundManipulator struct{}

// APIParams returns ["bg"].
func (m BackgroundManipulator) APIParams() []string { return []string{"bg"} }

// Run composites transparent areas of img onto the parsed background color.
func (m BackgroundManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	bg := params["bg"]
	if bg == "" {
		return img, nil
	}
	c := ParseColor(bg).ImageColor()
	img.BlendTransparency(c)
	return img, nil
}

// BorderManipulator implements PHP League\Glide\Manipulators\Border (params: border, dpr).
type BorderManipulator struct {
	Limits       Limits
	MaxImageSize int
}

// APIParams returns ["border", "dpr"].
func (m BorderManipulator) APIParams() []string { return []string{"border", "dpr"} }

// Run adds an overlay, shrink, or expand border around img.
func (m BorderManipulator) Run(_ context.Context, img *image.Image, params Params) (*image.Image, error) {
	raw := params["border"]
	if raw == "" {
		return img, nil
	}
	limits := m.Limits.normalize()
	dpr := resolveDPR(params["dpr"], limits.MaxDPR)

	parts := strings.Split(raw, ",")
	width, ok := ParseDimension(img.Width(), img.Height(), dpr, parts[0])
	if !ok || width <= 0 {
		return img, nil
	}

	colorStr := "ffffff"
	if len(parts) > 1 && parts[1] != "" {
		colorStr = parts[1]
	}
	color := ParseColor(colorStr).ImageColor()

	method := "overlay"
	if len(parts) > 2 {
		switch parts[2] {
		case "expand", "shrink":
			method = parts[2]
		}
	}

	switch method {
	case "expand":
		delta := phpRound(width * 2)
		newW := int64(img.Width()) + int64(delta)
		newH := int64(img.Height()) + int64(delta)
		if newW > int64(limits.MaxDimension) || newH > int64(limits.MaxDimension) {
			return nil, fmt.Errorf("%w: expanded border dimensions %dx%d exceed max dimension %d", ErrLimitExceeded, newW, newH, limits.MaxDimension)
		}
		if err := limits.CheckDimensions(int(newW), int(newH)); err != nil {
			return nil, err
		}
		if m.MaxImageSize > 0 && newW*newH > int64(m.MaxImageSize) {
			return nil, fmt.Errorf("%w: expanded border area %d exceeds max_image_size %d", ErrLimitExceeded, newW*newH, m.MaxImageSize)
		}
		if err := img.ResizeCanvasRelative(delta, delta, color, image.AlignCenter); err != nil {
			return nil, err
		}
	case "shrink":
		delta := phpRound(width * 2)
		newW := img.Width() - delta
		newH := img.Height() - delta
		if newW <= 0 || newH <= 0 {
			return nil, fmt.Errorf("%w: shrink border width %g exceeds image dimensions %dx%d", ErrLimitExceeded, width, img.Width(), img.Height())
		}
		if err := img.Resize(newW, newH); err != nil {
			return nil, err
		}
		if err := img.ResizeCanvasRelative(delta, delta, color, image.AlignCenter); err != nil {
			return nil, err
		}
	default: // overlay
		borderW := int(width)
		if borderW <= 0 {
			return img, nil
		}
		if err := img.DrawRectangle(0, 0, img.Width(), img.Height(), image.ColorTransparent, color, borderW); err != nil {
			return nil, err
		}
	}

	return img, nil
}
