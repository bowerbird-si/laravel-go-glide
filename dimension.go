package glide

import (
	"regexp"
	"strconv"
)

var relativeDimensionRe = regexp.MustCompile(`^(\d{1,2}|100)(w|h)$`)

// ParseDimension resolves a Glide dimension string (positive numeric pixels
// multiplied by dpr, or relative 0..100 "w"/"h" percentage of the image's axis),
// corresponding to PHP League\Glide\Manipulators\Helpers\Dimension::get.
func ParseDimension(width, height int, dpr float64, value string) (float64, bool) {
	if v, ok := parsePHPNumeric(value); ok && v > 0 {
		return v * dpr, true
	}

	m := relativeDimensionRe.FindStringSubmatch(value)
	if len(m) == 3 {
		pct, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, false
		}
		if m[2] == "h" {
			return float64(height) * (pct / 100.0), true
		}
		return float64(width) * (pct / 100.0), true
	}

	return 0, false
}
