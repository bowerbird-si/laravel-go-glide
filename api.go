package glide

import (
	"context"
	"fmt"
	"slices"

	"github.com/bowerbird-si/laravel-go-image"
)

// GlobalAPIParams lists the global query parameters accepted by Glide's API,
// matching PHP League\Glide\Api\Api::GLOBAL_API_PARAMS.
var GlobalAPIParams = []string{"p", "q", "fm", "s"}

// API runs the Glide image decode, manipulation pipeline, and encoding steps,
// corresponding to PHP League\Glide\Api\Api.
type API struct {
	manager      *image.Manager
	manipulators []Manipulator
	encoder      *Encoder
	limits       Limits
	maxImageSize int
	apiParams    []string
}

// NewAPI constructs an API with the given image manager, manipulators, limits,
// and optional maxImageSize (0 disables proportional max-image-size scaling).
func NewAPI(manager *image.Manager, manipulators []Manipulator, limits Limits, maxImageSize int) *API {
	normLimits := limits.normalize()
	if manager == nil {
		manager = image.NewManager(normLimits.ImageOptions())
	}
	a := &API{
		manager:      manager,
		manipulators: slices.Clone(manipulators),
		encoder:      NewEncoder(),
		limits:       normLimits,
		maxImageSize: maxImageSize,
	}
	a.rebuildAPIParams()
	return a
}

// DefaultManipulators constructs the 14 standard Glide manipulators in the
// exact pipeline order of PHP ServerFactory::getManipulators.
func DefaultManipulators(maxImageSize int, watermarks Filesystem, watermarksPathPrefix string, limits Limits) []Manipulator {
	normLimits := limits.normalize()
	return []Manipulator{
		OrientationManipulator{},
		CropManipulator{},
		SizeManipulator{MaxImageSize: maxImageSize, Limits: normLimits},
		BrightnessManipulator{},
		ContrastManipulator{},
		GammaManipulator{},
		SharpenManipulator{},
		FilterManipulator{},
		FlipManipulator{},
		BlurManipulator{Limits: normLimits},
		PixelateManipulator{},
		WatermarkManipulator{
			Watermarks:           watermarks,
			WatermarksPathPrefix: watermarksPathPrefix,
			Limits:               normLimits,
		},
		BackgroundManipulator{},
		BorderManipulator{Limits: normLimits, MaxImageSize: maxImageSize},
	}
}

func (a *API) rebuildAPIParams() {
	seen := make(map[string]struct{}, 32)
	out := make([]string, 0, 32)
	add := func(name string) {
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	for _, p := range GlobalAPIParams {
		add(p)
	}
	for _, m := range a.manipulators {
		for _, p := range m.APIParams() {
			add(p)
		}
	}
	a.apiParams = out
}

// APIParams returns a copy of all recognized API parameter names,
// corresponding to PHP Api::getApiParams.
func (a *API) APIParams() []string {
	return slices.Clone(a.apiParams)
}

// ValidateParams enforces pre-decode resource caps on params.
func (a *API) ValidateParams(params Params) error {
	return a.limits.ValidateParams(params, a.maxImageSize)
}

// Run decodes source bytes, applies every manipulator in order, and encodes the
// result, corresponding to PHP Api::run.
func (a *API) Run(ctx context.Context, source []byte, params Params) (*image.EncodedImage, error) {
	if err := a.limits.ValidateParams(params, a.maxImageSize); err != nil {
		return nil, err
	}
	if int64(len(source)) > a.limits.MaxInputBytes {
		return nil, fmt.Errorf("%w: source size %d exceeds max %d", ErrLimitExceeded, len(source), a.limits.MaxInputBytes)
	}

	img, err := a.manager.Read(source)
	if err != nil {
		return nil, err
	}

	for _, m := range a.manipulators {
		img, err = m.Run(ctx, img, params)
		if err != nil {
			return nil, err
		}
	}

	return a.encoder.Run(img, params)
}
