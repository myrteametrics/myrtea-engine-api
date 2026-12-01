package apikey

import (
	"strings"
	"testing"
)

func TestExtractKeyPrefix(t *testing.T) {
	for _, prefix := range []string{"myrtea", "myrtea_", "my_key", "", "_"} {
		key := GenerateAPIKey(prefix)
		got, err := ExtractKeyPrefix(key)
		if err != nil {
			t.Fatalf("prefix %q: unexpected error %v", prefix, err)
		}
		if got != prefix {
			t.Errorf("prefix %q: extracted %q from key %q", prefix, got, key)
		}
	}

	if _, err := ExtractKeyPrefix("nosepar"); err == nil {
		t.Error("expected an error for a key without separator")
	}
}

func TestGenerateAPIKeyRandomPartHasNoSeparator(t *testing.T) {
	for i := 0; i < 100; i++ {
		key := GenerateAPIKey("p")
		if strings.Contains(strings.TrimPrefix(key, "p"+ApiKeySeparator), ApiKeySeparator) {
			t.Fatalf("random part of %q contains the separator", key)
		}
	}
}
