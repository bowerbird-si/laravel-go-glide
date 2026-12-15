package glide

import (
	"fmt"
	"net/url"
	"strings"
)

// CleanRelativePath validates and normalizes a relative path for source,
// watermark, or cache storage. It rejects empty paths, absolute paths,
// drive prefixes, schemes, backslashes, NUL bytes, control characters,
// and "." or ".." path segments.
func CleanRelativePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if hasForbiddenPathChars(raw) {
		return "", fmt.Errorf("%w: forbidden character in path", ErrInvalidPath)
	}
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, "://") {
		return "", fmt.Errorf("%w: absolute or scheme path not allowed", ErrInvalidPath)
	}
	if hasDrivePrefix(raw) {
		return "", fmt.Errorf("%w: drive-prefixed path not allowed", ErrInvalidPath)
	}

	parts := strings.Split(raw, "/")
	cleaned := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" {
			return "", fmt.Errorf("%w: empty path segment", ErrInvalidPath)
		}
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: path traversal segment %q", ErrInvalidPath, seg)
		}
		cleaned = append(cleaned, seg)
	}
	if len(cleaned) == 0 {
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	return strings.Join(cleaned, "/"), nil
}

// CleanRequestPath validates an untrusted URL image path (after optional baseURL
// stripping) and performs a single percent-decoding pass (matching PHP rawurldecode)
// while rejecting path traversal, absolute paths, schemes, backslashes, and
// control characters both before and after decoding.
func CleanRequestPath(raw string, baseURL string) (string, error) {
	if hasForbiddenPathChars(raw) {
		return "", fmt.Errorf("%w: forbidden character in request path", ErrInvalidPath)
	}
	// Reject explicit absolute schemes or protocol-relative paths before trimming.
	if strings.Contains(raw, "://") || strings.HasPrefix(raw, "//") {
		return "", fmt.Errorf("%w: scheme or network path not allowed", ErrInvalidPath)
	}

	trimmed := strings.Trim(raw, "/")
	if baseURL != "" {
		prefix := baseURL + "/"
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.Trim(trimmed[len(prefix):], "/")
		}
	}
	if trimmed == "" {
		return "", fmt.Errorf("%w: image path missing", ErrFileNotFound)
	}

	// Validate segments BEFORE percent-decoding to catch raw traversal early.
	if err := checkSegments(trimmed); err != nil {
		return "", err
	}

	// Single rawurldecode pass (matching PHP Server::getSourcePath).
	decoded, err := url.PathUnescape(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: invalid percent-encoding", ErrInvalidPath)
	}
	if hasForbiddenPathChars(decoded) {
		return "", fmt.Errorf("%w: forbidden character after decoding", ErrInvalidPath)
	}
	if strings.HasPrefix(decoded, "/") || strings.Contains(decoded, "://") || hasDrivePrefix(decoded) {
		return "", fmt.Errorf("%w: absolute or scheme path after decoding", ErrInvalidPath)
	}

	// Re-validate segments AFTER decoding (blocks %2e%2e%2f, %2f..%2f, etc.).
	if err := checkSegments(decoded); err != nil {
		return "", err
	}

	return decoded, nil
}

// CleanPrefix normalizes a configured source, cache, or watermark path prefix.
// Empty prefix is allowed; non-empty prefixes must be safe relative paths.
func CleanPrefix(prefix string) (string, error) {
	trimmed := strings.Trim(prefix, "/")
	if trimmed == "" {
		return "", nil
	}
	return CleanRelativePath(trimmed)
}

func checkSegments(p string) error {
	for _, seg := range strings.Split(p, "/") {
		if seg == "" {
			return fmt.Errorf("%w: empty path segment", ErrInvalidPath)
		}
		if seg == "." || seg == ".." {
			return fmt.Errorf("%w: path traversal segment %q", ErrInvalidPath, seg)
		}
		if hasDrivePrefix(seg) {
			return fmt.Errorf("%w: drive-prefixed segment not allowed", ErrInvalidPath)
		}
	}
	return nil
}

func hasForbiddenPathChars(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == 0 || b == '\\' || b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

func hasDrivePrefix(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	return ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) && s[1] == ':'
}
