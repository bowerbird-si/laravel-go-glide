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
// When signKey is empty, URLs are unsigned.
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

// GetURL builds the URL for path and params, signing it when a Signer is set,
// corresponding to PHP UrlBuilder::getUrl.
func (b *URLBuilder) GetURL(path string, params Params) (string, error) {
	if hasControlOrNull(path) {
		return "", fmt.Errorf("%w: path contains control characters", ErrInvalidPath)
	}
	trimmedPath := strings.Trim(path, "/")
	if strings.ContainsAny(trimmedPath, "?#\\") {
		return "", fmt.Errorf("%w: path contains forbidden URL characters", ErrInvalidPath)
	}

	raw := b.baseURL + "/" + trimmedPath
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: invalid path", ErrInvalidPath)
	}

	urlPath := "/" + strings.Trim(parsed.Path, "/")

	outParams := params.Clone()
	if b.signer != nil {
		outParams = b.signer.AddSignature(urlPath, outParams)
	}

	var sb strings.Builder
	if parsed.Host != "" {
		if b.isRelativeDomain {
			sb.WriteString("//")
			sb.WriteString(parsed.Host)
		} else {
			sb.WriteString(parsed.Scheme)
			sb.WriteString("://")
			sb.WriteString(parsed.Host)
		}
	}
	sb.WriteString(urlPath)
	if len(outParams) > 0 {
		sb.WriteByte('?')
		sb.WriteString(PHPBuildQuery(outParams))
	}
	return sb.String(), nil
}
