package glide

import "errors"

var (
	// ErrFileNotFound corresponds to PHP League\Glide\Filesystem\FileNotFoundException.
	ErrFileNotFound = errors.New("glide: file not found")
	// ErrFilesystem corresponds to PHP League\Glide\Filesystem\FilesystemException.
	ErrFilesystem = errors.New("glide: filesystem error")
	// ErrSignatureMissing corresponds to PHP SignatureException('Signature is missing.').
	ErrSignatureMissing = errors.New("glide: signature is missing")
	// ErrSignatureInvalid corresponds to PHP SignatureException('Signature is not valid.').
	ErrSignatureInvalid = errors.New("glide: signature is not valid")
	// ErrInvalidPath reports a rejected path (traversal, absolute path, control characters, or scheme).
	ErrInvalidPath = errors.New("glide: invalid path")
	// ErrInvalidFormat corresponds to PHP InvalidArgumentException for an unknown fm parameter.
	ErrInvalidFormat = errors.New("glide: invalid image format")
	// ErrUnsupportedFormat reports a valid Glide format whose codec is unavailable in pure Go.
	ErrUnsupportedFormat = errors.New("glide: unsupported image format")
	// ErrLimitExceeded reports that a source, watermark, or requested manipulation exceeds configured limits.
	ErrLimitExceeded = errors.New("glide: resource limit exceeded")
	// ErrInvalidConfig reports missing or invalid server, signer, or limit configuration.
	ErrInvalidConfig = errors.New("glide: invalid configuration")
)
