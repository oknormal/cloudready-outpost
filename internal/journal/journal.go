// Package journal is the log on this computer: what CloudReady asked for, and what was started. Nothing of it is ever sent.
package journal

import (
	"fmt"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// It has at most two files of this size, the one that is written and the one before.
const most = 1 << 20

const longest = 600

// Keys never belong in here, and the commands of agents and the errors of other programs can have some. These are the usual forms of them, and what stands
// after a name that says it. What is in the groups of an expression stays.
var secrets = func() (all []*regexp.Regexp) {
	const (
		name  = `(?:key|token|secret|pass|password|passwd|passphrase|credentials?)`
		value = `(?:"[^"]*"|'[^']*'|[^\s"'&;,]+)`
	)
	for _, one := range []string{
		`()gcp?_[A-Za-z0-9_-]{43}`,
		`()\b[a-z0-9]{32,64}\b`,
		`()\b(?:[sr]k[_-]|gh[opsur]_|github_pat_|glpat-|npm_|xox[a-z]-|AIza)[A-Za-z0-9_-]{16,}`,
		`()\bA[KS]IA[A-Z0-9]{16}\b`,
		`()\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`,
		`(?i)([\w.-]*` + name + `["']?=)` + value,
		`(?i)((?:["'][\w.-]*` + name + `["']|[\w.]+[_-]` + name + `|\bpassword)\s*:\s*)` + value,
		`(?i)((?:^|[\s"'])--?[\w.-]*` + name + `["']?\s+)` + value,
		`(?i)(\bBearer\s+|\bAuthorization["']?\s*[:=]\s*["']?\w+\s+)[^\s"']+`,
		`(://[^/\s:@]*:)[^/\s@]+(@)`,
		`(://)[^/\s:@]{16,}(@)`,
	} {
		all = append(all, regexp.MustCompile(one))
	}
	return all
}()

func withoutSecrets(text string) string {
	for _, one := range secrets {
		text = one.ReplaceAllString(text, "${1}[key]${2}")
	}
	return text
}

type Journal struct {
	path string
	most int64
	mu   sync.Mutex
}

func Open(path string) *Journal { return &Journal{path: path, most: most} }

// Before is the name of the older file.
func Before(path string) string { return path + ".1" }

// Write adds one line. When it can't be written, the program goes on without it.
func (j *Journal) Write(format string, values ...any) {
	line := protocol.Line(withoutSecrets(fmt.Sprintf(format, values...)), longest)
	j.mu.Lock()
	defer j.mu.Unlock()
	if info, err := os.Stat(j.path); err == nil && info.Size() > j.most {
		os.Rename(j.path, Before(j.path))
	}
	file, err := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}
