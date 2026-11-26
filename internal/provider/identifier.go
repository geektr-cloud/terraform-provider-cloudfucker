package provider

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const (
	cloudflareIdentifierAPIPrefix  = "com.cloudflare.api."
	cloudflareIdentifierEdgePrefix = "com.cloudflare.edge."
)

// validateCloudflareIdentifier validates the shared shape of permission group
// scopes and token resource keys. Character content is deliberately not
// enumerated: any non-whitespace, non-control rune is allowed after the
// prefix, and JSON encoding is responsible for escaping it.
func validateCloudflareIdentifier(identifier string) error {
	prefix, suffix, ok := splitCloudflareIdentifier(identifier)
	if !ok {
		return errors.New("must be a complete com.cloudflare.api.* or com.cloudflare.edge.* identifier")
	}

	if suffix == "" {
		return fmt.Errorf("must include a non-empty suffix after %q", prefix)
	}

	for _, segment := range strings.Split(suffix, ".") {
		if segment == "" {
			return errors.New("must not contain empty dot-separated segments")
		}
	}

	for _, char := range suffix {
		if unicode.IsSpace(char) || unicode.IsControl(char) {
			return errors.New("must not contain whitespace or control characters")
		}
	}

	return nil
}

func splitCloudflareIdentifier(identifier string) (prefix string, suffix string, ok bool) {
	switch {
	case strings.HasPrefix(identifier, cloudflareIdentifierAPIPrefix):
		return cloudflareIdentifierAPIPrefix, identifier[len(cloudflareIdentifierAPIPrefix):], true
	case strings.HasPrefix(identifier, cloudflareIdentifierEdgePrefix):
		return cloudflareIdentifierEdgePrefix, identifier[len(cloudflareIdentifierEdgePrefix):], true
	default:
		return "", "", false
	}
}
