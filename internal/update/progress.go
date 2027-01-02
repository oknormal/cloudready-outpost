package update

import (
	"context"
	"io"
	"time"
)

// Progress is transient, local update activity. Total is zero when the server
// doesn't give a usable size. Bytes describe File, not the whole release.
type Progress struct {
	Phase      string `json:"phase,omitempty"`
	File       string `json:"file,omitempty"`
	Downloaded int64  `json:"downloaded,omitempty"`
	Total      int64  `json:"total,omitempty"`
}

type progressKey struct{}

func report(ctx context.Context, p Progress) {
	if show, ok := ctx.Value(progressKey{}).(func(Progress)); ok {
		show(p)
	}
}

type downloadReader struct {
	io.Reader
	ctx      context.Context
	came     func() // is called for each piece
	progress Progress
	last     time.Time
}

func (r *downloadReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.progress.Downloaded += int64(n)
	if n > 0 {
		r.came()
	}
	if time.Since(r.last) >= 100*time.Millisecond || err != nil {
		report(r.ctx, r.progress)
		r.last = time.Now()
	}
	return n, err
}
