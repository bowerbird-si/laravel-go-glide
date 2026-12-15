package glide

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

// SignatureAlgorithm selects the digest used by Signature.
type SignatureAlgorithm uint8

const (
	// AlgorithmHMACSHA256 signs ltrim(path, "/") + "?" + http_build_query(params)
	// with HMAC-SHA256 (lowercase hex), verified in constant time. This is the default.
	AlgorithmHMACSHA256 SignatureAlgorithm = iota
	// AlgorithmGlideCompat matches PHP league/glide 4.2.1's legacy MD5 signature format
	// (hex MD5 of signKey + ":" + ltrim(path, "/") + "?" + http_build_query(params)),
	// verified in constant time. Opt-in for interoperability with existing PHP-signed URLs.
	AlgorithmGlideCompat
)

// Signer signs and validates Glide image URLs, corresponding to PHP
// League\Glide\Signatures\SignatureInterface.
type Signer interface {
	// AddSignature returns a copy of params with the "s" signature parameter set.
	AddSignature(path string, params Params) Params
	// ValidateRequest verifies the "s" signature parameter in constant time.
	ValidateRequest(path string, params Params) error
	// GenerateSignature computes the signature string for path and params.
	GenerateSignature(path string, params Params) string
}

// Signature generates and validates URL signatures in constant time,
// corresponding to PHP League\Glide\Signatures\Signature.
type Signature struct {
	signKey []byte
	algo    SignatureAlgorithm
}

// NewSignature constructs an HMAC-SHA256 Signature verified in constant time
// (the Go counterpart of PHP SignatureFactory::create). Use NewLegacyMD5Signature
// when interoperability with existing PHP league/glide 4.x MD5 signatures is required.
func NewSignature(signKey string) (*Signature, error) {
	return NewHMACSignature(signKey)
}

// NewHMACSignature constructs an HMAC-SHA256 URL signer verified in constant time.
func NewHMACSignature(signKey string) (*Signature, error) {
	if signKey == "" {
		return nil, fmt.Errorf("%w: sign key must not be empty", ErrInvalidConfig)
	}
	return &Signature{
		signKey: []byte(signKey),
		algo:    AlgorithmHMACSHA256,
	}, nil
}

// NewLegacyMD5Signature constructs a Signature compatible with PHP league/glide
// 4.2.1's legacy MD5 signature format, verified in constant time.
func NewLegacyMD5Signature(signKey string) (*Signature, error) {
	if signKey == "" {
		return nil, fmt.Errorf("%w: sign key must not be empty", ErrInvalidConfig)
	}
	return &Signature{
		signKey: []byte(signKey),
		algo:    AlgorithmGlideCompat,
	}, nil
}

// SignatureFactoryCreate corresponds to PHP SignatureFactory::create($signKey),
// defaulting to HMAC-SHA256 verified in constant time.
func SignatureFactoryCreate(signKey string) (*Signature, error) {
	return NewSignature(signKey)
}

// Algorithm returns the signature algorithm configured on s.
func (s *Signature) Algorithm() SignatureAlgorithm {
	return s.algo
}

// AddSignature returns a copy of params with "s" set to the computed signature,
// corresponding to PHP Signature::addSignature.
func (s *Signature) AddSignature(path string, params Params) Params {
	out := params.Clone()
	out["s"] = s.GenerateSignature(path, params)
	return out
}

// ValidateRequest verifies that params["s"] is present and matches the expected
// signature using constant-time comparison, corresponding to PHP
// Signature::validateRequest.
func (s *Signature) ValidateRequest(path string, params Params) error {
	if s == nil || len(s.signKey) == 0 {
		return fmt.Errorf("%w: signer is not configured", ErrInvalidConfig)
	}
	provided, ok := params["s"]
	if !ok || provided == "" {
		return ErrSignatureMissing
	}
	if hasControlOrNull(path) {
		return ErrSignatureInvalid
	}
	for k, v := range params {
		if hasControlOrNull(k) || hasControlOrNull(v) {
			return ErrSignatureInvalid
		}
	}
	expected := s.GenerateSignature(path, params)
	if subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		return ErrSignatureInvalid
	}
	return nil
}

// GenerateSignature computes the signature for path and params (ignoring any
// existing "s" parameter), corresponding to PHP Signature::generateSignature.
func (s *Signature) GenerateSignature(path string, params Params) string {
	filtered := make(Params, len(params))
	for k, v := range params {
		if k == "s" {
			continue
		}
		filtered[k] = v
	}

	payload := strings.TrimLeft(path, "/") + "?" + PHPBuildQuery(filtered)

	switch s.algo {
	case AlgorithmHMACSHA256:
		mac := hmac.New(sha256.New, s.signKey)
		_, _ = mac.Write([]byte(payload))
		return hex.EncodeToString(mac.Sum(nil))
	default:
		// Matches PHP League\Glide\Signatures\Signature::generateSignature.
		h := md5.New() //nolint:gosec // required for PHP league/glide 4.2.1 wire compatibility
		_, _ = h.Write(s.signKey)
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(payload))
		return hex.EncodeToString(h.Sum(nil))
	}
}

func hasControlOrNull(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}
