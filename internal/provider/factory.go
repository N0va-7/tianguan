package provider

import (
	"fmt"

	"tianguan/internal/config"
	"tianguan/internal/secrets"
)

// FromConfig constructs a configured provider instance. Provider-specific API
// keys may be plaintext in config for local development, but secret:// refs are
// the supported durable form.
func FromConfig(name string, pc config.ProviderConfig, store *secrets.Store) (Provider, error) {
	key := pc.APIKey
	if store != nil {
		if resolved, ok := store.Resolve(key); ok {
			key = resolved
		} else if len(key) >= len(secrets.RefPrefix) && key[:len(secrets.RefPrefix)] == secrets.RefPrefix {
			return nil, fmt.Errorf("secret reference %q not found", key)
		}
	}
	switch pc.Type {
	case "anthropic":
		return NewAnthropic(name, key, pc.BaseURL), nil
	case "openai", "google", "openai-compatible":
		return nil, fmt.Errorf("provider type %q is not implemented in M1", pc.Type)
	case "":
		return nil, fmt.Errorf("provider %q has no type", name)
	default:
		return nil, fmt.Errorf("unknown provider type %q", pc.Type)
	}
}
