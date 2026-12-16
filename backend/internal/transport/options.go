package transport

import (
	"fmt"
	"time"
)

// StringOption returns opts[key] as a string, or def when it is absent.
func StringOption(opts map[string]any, key, def string) (string, error) {
	v, ok := opts[key]
	if !ok {
		return def, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("option %q must be a string", key)
	}
	return s, nil
}

// BoolOption returns opts[key] as a bool, or def when it is absent.
func BoolOption(opts map[string]any, key string, def bool) (bool, error) {
	v, ok := opts[key]
	if !ok {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("option %q must be a boolean", key)
	}
	return b, nil
}

// IntOption returns opts[key] as an int, or def when it is absent.
func IntOption(opts map[string]any, key string, def int) (int, error) {
	v, ok := opts[key]
	if !ok {
		return def, nil
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case uint64:
		return int(n), nil
	case float64:
		if n != float64(int(n)) {
			return 0, fmt.Errorf("option %q must be an integer", key)
		}
		return int(n), nil
	default:
		return 0, fmt.Errorf("option %q must be an integer", key)
	}
}

// DurationOption returns opts[key] as a time.Duration, or def when it is absent.
func DurationOption(opts map[string]any, key string, def time.Duration) (time.Duration, error) {
	v, ok := opts[key]
	if !ok {
		return def, nil
	}
	switch d := v.(type) {
	case time.Duration:
		return d, nil
	case string:
		parsed, err := time.ParseDuration(d)
		if err != nil {
			return 0, fmt.Errorf("option %q: %w", key, err)
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("option %q must be a duration string", key)
	}
}
