package glide

import (
	"fmt"
	"net/url"
	"strings"
)

// URLBuilder generates (optionally signed) Glide image URLs, corresponding to
// PHP League\Glide\Urls\UrlBuilder.
type URLBuilder struct {
	baseURL          string
	isRelativeDomain bool
	signer           Signer
}

// NewURLBuilder constructs a URLBuilder with an optional Signer,
// corresponding to PHP UrlBuilder::__construct.
func NewURLBuilder(baseURL string, signer Signer) *URLBuilder {
	b := &URLBuilder{}
	b.SetBaseURL(baseURL)
	b.SetSignature(signer)
	return b
}

// URLBuilderFactoryCreate constructs a URLBuilder with an optional signKey,
// corresponding to PHP UrlBuilderFactory::create($baseUrl, $signKey).
// When signKey is empty, URLs are unsigned; otherwise HMAC-SHA256 is used.
func URLBuilderFactoryCreate(baseURL string, signKey string) (*URLBuilder, error) {
	var signer Signer
	if signKey != "" {
		s, err := SignatureFactoryCreate(signKey)
		if err != nil {
			return nil, err
		}
		signer = s
	}
	return NewURLBuilder(baseURL, signer), nil
}

// SetBaseURL updates the base URL prefix, corresponding to PHP UrlBuilder::setBaseUrl.
func (b *URLBuilder) SetBaseURL(baseURL string) {
	b.isRelativeDomain = false
	if strings.HasPrefix(baseURL, "//") {
		baseURL = "http:" + baseURL
		b.isRelativeDomain = true
	}
	b.baseURL = strings.TrimRight(baseURL, "/")
}

// SetSignature sets or clears the URL signer, corresponding to PHP UrlBuilder::setSignature.
func (b *URLBuilder) SetSignature(signer Signer) {
	b.signer = signer
}

// GetURL builds the URL for a decoded relative image path and params, signing
// the canonical decoded URL path when a Signer is set and escaping each path
// segment cleanly with url.PathEscape so literal characters such as spaces,
// "%", and "#" round-trip without fragment or origin smuggling.
func (b *URLBuilder) GetURL(imagePath string, params Params) (string, error) {
	// Parse and validate baseURL independently so path characters cannot alter scheme/host.
	var parsedBase *url.URL
	if b.baseURL != "" {
		if hasControlOrNull(b.baseURL) {
			return "", fmt.Errorf("%w: base URL contains control characters", ErrInvalidPath)
		}
		var err error
		parsedBase, err = url.Parse(b.baseURL)
		if err != nil {
			return "", fmt.Errorf("%w: invalid base URL", ErrInvalidPath)
		}
		if parsedBase.RawQuery != "" || parsedBase.Fragment != "" {
			return "", fmt.Errorf("%w: base URL must not contain query or fragment", ErrInvalidPath)
		}
	} else {
		parsedBase = &url.URL{}
	}

	if hasForbiddenPathChars(imagePath) {
		return "", fmt.Errorf("%w: path contains forbidden characters", ErrInvalidPath)
	}
	if strings.Contains(imagePath, "://") || strings.HasPrefix(imagePath, "//") {
		return "", fmt.Errorf("%w: scheme or network path not allowed", ErrInvalidPath)
	}
	trimmedPath := strings.Trim(imagePath, "/")
	if trimmedPath == "" {
		return "", fmt.Errorf("%w: empty image path", ErrInvalidPath)
	}
	if strings.Contains(trimmedPath, "?") {
		return "", fmt.Errorf("%w: path must not contain query delimiter", ErrInvalidPath)
	}
	for k, v := range params {
		if hasControlOrNull(k) || hasControlOrNull(v) {
			return "", fmt.Errorf("%w: parameter %q contains control characters", ErrInvalidPath, k)
		}
	}

	// Validate path segments cleanly and reject percent-encoded traversal attempts.
	cleanPath, err := CleanRelativePath(trimmedPath)
	if err != nil {
		return "", err
	}
	for _, seg := range strings.Split(cleanPath, "/") {
		if unesc, err := url.PathUnescape(seg); err == nil {
			if unesc == "." || unesc == ".." || strings.ContainsAny(unesc, "/\\") || hasForbiddenPathChars(unesc) {
				return "", fmt.Errorf("%w: encoded traversal or separator in segment %q", ErrInvalidPath, seg)
			}
		}
	}

	baseSegs := splitNonEmptyPath(parsedBase.Path)
	pathSegs := strings.Split(cleanPath, "/")
	allSegs := make([]string, 0, len(baseSegs)+len(pathSegs))
	allSegs = append(allSegs, baseSegs...)
	allSegs = append(allSegs, pathSegs...)

	// Canonical decoded path signed by Signer (matches Go net/http r.URL.Path).
	canonicalDecodedPath := "/" + strings.Join(allSegs, "/")

	// Escape each segment for wire serialization so spaces, %, #, etc. preserve origin and storage key.
	escapedSegs := make([]string, len(allSegs))
	for i, seg := range allSegs {
		escapedSegs[i] = url.PathEscape(seg)
	}
	escapedPath := "/" + strings.Join(escapedSegs, "/")

	outParams := params.Clone()
	if b.signer != nil {
		outParams = b.signer.AddSignature(canonicalDecodedPath, outParams)
	}

	var sb strings.Builder
	if parsedBase.Host != "" {
		if b.isRelativeDomain {
			sb.WriteString("//")
			sb.WriteString(parsedBase.Host)
		} else {
			sb.WriteString(parsedBase.Scheme)
			sb.WriteString("://")
			sb.WriteString(parsedBase.Host)
		}
	}
	sb.WriteString(escapedPath)
	if len(outParams) > 0 {
		sb.WriteByte('?')
		sb.WriteString(PHPBuildQuery(outParams))
	}
	return sb.String(), nil
}

func splitNonEmptyPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}
