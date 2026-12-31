package acp

import (
	"encoding/json/v2"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/known"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// geminiReset uses only an absolute quota reset from Google's typed error
// metadata. RetryInfo delays describe retries, not the end of a usage limit.
// Gemini CLI 0.74.1's usual 429 has no reset, so Until stays unknown then.
func geminiReset(kind settings.Kind, no *Wrong, now time.Time) {
	if !no.Limit || !no.Until.IsZero() {
		return
	}
	if a := known.Of(kind); a == nil || a.ID != "gemini" {
		return
	}
	var visit func(any, int)
	visit = func(value any, depth int) {
		if depth > 8 {
			return
		}
		switch value := value.(type) {
		case string:
			// ACP may put the provider's JSON in an error message with a prefix.
			start, end := strings.IndexByte(value, '{'), strings.LastIndexByte(value, '}')
			if start < 0 || end < start {
				return
			}
			var decoded any
			if json.Unmarshal([]byte(value[start:end+1]), &decoded) == nil {
				visit(decoded, depth+1)
			}
		case []any:
			for _, detail := range value {
				visit(detail, depth+1)
			}
		case map[string]any:
			if value["@type"] == "type.googleapis.com/google.rpc.ErrorInfo" {
				if metadata, ok := value["metadata"].(map[string]any); ok {
					if reset, ok := metadata["quotaResetTime"].(string); ok {
						if at, err := time.Parse(time.RFC3339Nano, reset); err == nil && at.After(now) && at.After(no.Until) {
							no.Until = at
						}
					}
				}
			}
			// Only provider error envelopes, never arbitrary metadata fields.
			for _, key := range []string{"error", "details", "message"} {
				visit(value[key], depth+1)
			}
		}
	}
	var data any
	if json.Unmarshal(no.Data, &data) == nil {
		visit(data, 0)
	}
	visit(no.Message, 0)
}
