package acp

import (
	"encoding/json/jsontext"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestGeminiReset(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	info := func(reset string) string {
		return fmt.Sprintf(`{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","domain":"googleapis.com","metadata":{"quotaResetTime":%q}}`, reset)
	}
	valid := info(future.Format(time.RFC3339Nano))
	for _, tt := range []struct {
		name, data, message string
		want                time.Time
	}{
		{"error info", valid, "", future},
		{"provider envelope", `{"error":{"code":429,"details":[` + valid + `]}}`, "", future},
		{"message envelope", "", `Error when generating content: {"error":{"code":429,"details":[` + valid + `]}}`, future},
		{"string details", fmt.Sprintf(`{"details":%q}`, `Provider error: {"error":{"details":[`+valid+`]}}`), "", future},
		{"untruncated data", `{"message":"` + strings.Repeat("x", 600) + `","details":[` + valid + `]}`, "", future},
		{"offset timestamp", info("2026-12-31T08:00:00-05:00"), "", future},
		{"past", info(now.Add(-time.Hour).Format(time.RFC3339)), "", time.Time{}},
		{"present", info(now.Format(time.RFC3339)), "", time.Time{}},
		{"invalid timestamp", info("tomorrow"), "", time.Time{}},
		{"numeric timestamp", strings.Replace(valid, `"2026-12-31T13:00:00Z"`, "1798722000", 1), "", time.Time{}},
		{"untyped metadata", `{"metadata":{"quotaResetTime":"2026-12-31T13:00:00Z"}}`, "", time.Time{}},
		{"wrong type", strings.Replace(valid, "google.rpc.ErrorInfo", "example.ErrorInfo", 1), "", time.Time{}},
		{"unrelated field", `{"request":` + valid + `}`, "", time.Time{}},
		{"retry only", `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"3600s"},{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED","metadata":{"quotaResetDelay":"3600s"}}]}}`, "", time.Time{}},
		{"ordinary 429", `{"error":{"code":429,"message":"You have exhausted your capacity on this model. Please try again later.","status":"RESOURCE_EXHAUSTED"}}`, "", time.Time{}},
		{"malformed", `{"error":`, "", time.Time{}},
		{"plain text", "", "429 retry in 60 seconds, reset tomorrow", time.Time{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			no := &Wrong{Limit: true, Data: jsontext.Value(tt.data), Message: tt.message}
			geminiReset(settings.Kind{Command: []string{"/bin/gemini", "--acp"}}, no, now)
			if !no.Until.Equal(tt.want) {
				t.Fatalf("Until = %v, want %v", no.Until, tt.want)
			}
		})
	}
	for _, tt := range []struct {
		name    string
		command []string
		limit   bool
		until   time.Time
		want    time.Time
	}{
		{"npx Gemini", []string{"/bin/npx", "@google/gemini-cli", "--acp"}, true, time.Time{}, future},
		{"another CLI", []string{"/bin/quill"}, true, time.Time{}, time.Time{}},
		{"not limited", []string{"/bin/gemini"}, false, time.Time{}, time.Time{}},
		{"existing reset", []string{"/bin/gemini"}, true, now.Add(2 * time.Hour), now.Add(2 * time.Hour)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			no := &Wrong{Limit: tt.limit, Until: tt.until, Data: jsontext.Value(valid)}
			geminiReset(settings.Kind{Command: tt.command}, no, now)
			if !no.Until.Equal(tt.want) {
				t.Fatalf("Until = %v, want %v", no.Until, tt.want)
			}
		})
	}
}
