package glide

import (
	"errors"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Params represents image manipulation query parameters, matching PHP's
// associative parameter arrays passed to Glide's Server, Api, Signature, and UrlBuilder.
type Params map[string]string

// Clone returns a shallow copy of p.
func (p Params) Clone() Params {
	if len(p) == 0 {
		return Params{}
	}
	return maps.Clone(p)
}

// ParamsFromQuery extracts the first value for each query key from values.
func ParamsFromQuery(values url.Values) Params {
	if len(values) == 0 {
		return Params{}
	}
	out := make(Params, len(values))
	for k, vals := range values {
		if len(vals) > 0 {
			out[k] = vals[0]
		} else {
			out[k] = ""
		}
	}
	return out
}

// PHPBuildQuery encodes params with keys sorted lexicographically using
// RFC 1738 form encoding, matching PHP's ksort + http_build_query.
func PHPBuildQuery(params Params) string {
	if len(params) == 0 {
		return ""
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(phpQueryEscape(k))
		b.WriteByte('=')
		b.WriteString(phpQueryEscape(params[k]))
	}
	return b.String()
}

// phpQueryEscape matches PHP's PHP_QUERY_RFC1738 (urlencode):
// unreserved: A-Z a-z 0-9 - _ .
// space -> '+'
// everything else (including '~') -> %XX uppercase hex.
func phpQueryEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String()
}

// parsePHPNumeric parses a PHP is_numeric string (trimmed decimal/float/scientific)
// to float64. It rejects NaN, Inf, hex prefixes, underscores, and non-numeric suffixes.
func parsePHPNumeric(s string) (float64, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false
	}
	if strings.ContainsAny(trimmed, "_xXpP") {
		return 0, false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "inf") || strings.Contains(lower, "nan") {
		return 0, false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// parsePHPInt parses a string the way PHP's (int) cast handles numeric inputs
// and numeric prefixes for width/height parameters (e.g. "100" -> 100,
// "100.1" -> 100, "2e1" -> 20, "2e1px" -> 20, "-5" -> -5, "abc" -> 0).
// Returns overflow=true if a positive numeric value exceeds safe integer bounds.
func parsePHPInt(s string) (val int, ok bool, overflow bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false, false
	}

	prefix, neg, hasPrefix := scanPHPNumericPrefix(trimmed)
	if !hasPrefix {
		return 0, false, false
	}

	// Parse float (handles integer, decimal, and scientific notation prefixes).
	v, err := strconv.ParseFloat(prefix, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			if !neg {
				return 0, false, true
			}
			return -1, true, false
		}
		return 0, false, false
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		if !neg {
			return 0, false, true
		}
		return -1, true, false
	}
	trunc := math.Trunc(v)
	if trunc > 1e9 {
		return 0, false, true
	}
	if trunc < -1e9 {
		return -1, true, false
	}
	return int(trunc), true, false
}

// scanPHPNumericPrefix scans the maximal leading PHP numeric token:
// [+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?
func scanPHPNumericPrefix(s string) (prefix string, neg bool, ok bool) {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	intStart := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	hasDigits := i > intStart
	if i < len(s) && s[i] == '.' {
		dotPos := i
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i > fracStart {
			hasDigits = true
		} else if !hasDigits {
			return "", false, false
		} else {
			// Keep trailing dot only if followed by valid exponent or end; PHP parses "10." as 10.
			_ = dotPos
		}
	}
	if !hasDigits {
		return "", false, false
	}
	// Optional exponent only when followed by at least one digit.
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		expPos := i
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		expDigitStart := j
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > expDigitStart {
			i = j
		} else {
			i = expPos
		}
	}
	return s[:i], neg, true
}

// parsePHPBool mirrors PHP's filter_var($v, FILTER_VALIDATE_BOOLEAN).
func parsePHPBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// phpRound rounds half away from zero, matching PHP's round().
func phpRound(v float64) int {
	return int(math.Round(v))
}
