package journal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func TestJournal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	j := Open(path)
	j.most = 1000
	credential := protocol.NewCredential()
	j.Write("a name with\n2026-01-01 a line of its own, %s and /mcp/%s", credential, strings.Repeat("a1", 16))
	data, _ := os.ReadFile(path)
	if text := string(data); strings.Count(text, "\n") != 1 || strings.Contains(text, credential) || strings.Contains(text, "a1a1") ||
		strings.Count(text, "[key]") != 2 {
		t.Errorf("wrong: %s", text)
	}
	for range 200 {
		j.Write("%s", strings.Repeat("long ", 500))
	}
	all, _ := os.ReadDir(filepath.Dir(path))
	if len(all) != 2 {
		t.Errorf("%d files", len(all))
	}
	for _, one := range all {
		if info, _ := one.Info(); info.Size() > 2000 {
			t.Errorf("%s has %d bytes", one.Name(), info.Size())
		}
	}
}

func TestKeysAreNotInTheLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	j := Open(path)
	for _, one := range []struct{ line, want string }{
		{"no " + protocol.NewProductCredential(), "no [key]"},
		{"STRIPE_KEY=sk_live_0123456789AbCdEf npm run deploy", "STRIPE_KEY=[key] npm run deploy"},
		{`DB_PASSWORD="a b" API_TOKEN='c d' X=1 ./ship --prod`, "DB_PASSWORD=[key] API_TOKEN=[key] X=1 ./ship --prod"},
		{"npm run deploy -- --token hunter2 --env live", "npm run deploy -- --token [key] --env live"},
		{"deploy --api-key=hunter2 --dry-run", "deploy --api-key=[key] --dry-run"},
		{`Testing Quill: ["/bin/quill" "--api-key" "hunter2" "--acp"]`, `Testing Quill: ["/bin/quill" "--api-key" [key] "--acp"]`},
		{"curl -H 'Authorization: Bearer 0123456789AbCdEf' https://deploy.example", "curl -H 'Authorization: Bearer [key]' https://deploy.example"},
		{"curl -H 'Authorization: Basic c2FtOmh1' -H 'X-Api-Key: abc' https://a.example/?token=abc&b=1",
			"curl -H 'Authorization: Basic [key]' -H 'X-Api-Key: [key]' https://a.example/?token=[key]&b=1"},
		{`curl -d '{"token": "abc", "name": "x"}'`, `curl -d '{"token": [key], "name": "x"}'`},
		{"git push https://sam:hunter2@example.com/shop.git", "git push https://sam:[key]@example.com/shop.git"},
		{"git push https://0123456789AbCdEf@example.com/shop.git", "git push https://[key]@example.com/shop.git"},
		{"ghp_0123456789AbCdEf0123456789AbCdEf0123 sk-ant-api03-0123456789AbCdEf AKIA0123456789ABCDEF eyJhbGciOi.eyJzdWIi.c2ln", "[key] [key] [key] [key]"},

		{"git push ssh://git@example.com/shop.git", "git push ssh://git@example.com/shop.git"},
		{"Can't read the key: the file is missing", "Can't read the key: the file is missing"},
		{"npm run test -- --run pass ./tokens task-force-one-two-three", "npm run test -- --run pass ./tokens task-force-one-two-three"},
	} {
		os.Remove(path)
		j.Write("%s", one.line)
		data, _ := os.ReadFile(path)
		if _, got, _ := strings.Cut(strings.TrimSpace(string(data)), "  "); got != one.want {
			t.Errorf("%s\nis   %s\nnot  %s", one.line, got, one.want)
		}
	}
}
