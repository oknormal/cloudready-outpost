package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// git-lfs sends its files from a hook before the push. Hooks don't run here, so that is done here too, with the files from the own repository: git-lfs sends whatever
// is in the place of one, also what a link leads to.

var (
	pointer = regexp.MustCompile(`^version https://git-lfs\.github\.com/spec/[^\n]*\n(?:[^\n]*\n)*?oid sha256:([0-9a-f]{64})\n`)
	// A project can have these files on another server than its commits
	lfsElsewhere = regexp.MustCompile(`^(lfs\.(push)?url|remote\..*\.lfs(push)?url)$`)
)

// largestPointer is more than what stands for a file of Git LFS in a commit can have.
const largestPointer = 1 << 10

// large says which files of Git LFS a push needs that the remote doesn't have, and gets them from the folder. `there` are the branches of the remote.
func (r *Remotes) large(ctx context.Context, f *repository, name, commit string, there map[string]string) ([]string, error) {
	if info, err := os.Lstat(filepath.Join(f.git, "lfs", "objects")); err != nil || !info.IsDir() {
		return nil, nil // git-lfs never made a file here
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	files, err := r.pointers(ctx, f, name, commit, there)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	no := func(why string) error {
		return fmt.Errorf("nothing was pushed: this needs %d files of Git LFS that the remote doesn't have, and %s. The person can push it with git in a terminal", len(files), why)
	}
	if find("git-lfs") == "" {
		return nil, no("git-lfs isn't installed on this computer, or Outpost doesn't find it")
	}
	if said, _ := r.git(ctx, r.path(f), "config", "--blob", commit+":.lfsconfig", "--no-includes", "--name-only", "--get-regexp", lfsElsewhere.String()); said != "" || f.elsewhere {
		return nil, no("the project has them on another server (lfs.url), where Outpost sends nothing")
	}
	from, err := open(f)
	if err != nil {
		return nil, err
	}
	defer from.Close()
	for _, id := range files {
		file := "lfs/objects/" + id[:2] + "/" + id[2:4] + "/" + id
		at := filepath.Join(r.path(f), filepath.FromSlash(file))
		if _, err := os.Lstat(at); err != nil {
			if err := r.share(from, f.git, file, at); err != nil {
				return nil, err
			}
		}
		if !hasSum(at, id) {
			os.Remove(at)
			return nil, no("one of them isn't in .git/lfs/objects of the folder: " + id)
		}
	}
	return files, nil
}

// pointers are the files of Git LFS that are in commits which the remote doesn't have.
func (r *Remotes) pointers(ctx context.Context, f *repository, name, commit string, there map[string]string) (files []string, err error) {
	// What the folder knows of the remote counts too: somebody can have added to a branch since, and that commit isn't here
	if _, err := r.take(ctx, r.path(f), f, "--prune", "+refs/remotes/"+name+"/*:refs/seen/*"); err != nil {
		return nil, err
	}
	has := ""
	for _, id := range there {
		has += "^" + id + "\n"
	}
	list, err := r.git(reads(ctx, has), r.path(f), "rev-list", "--objects", "--ignore-missing", "--missing=allow-any", "--stdin", commit, "--not", "--glob=refs/seen/*")
	if err != nil {
		return nil, err
	}
	var ids, small strings.Builder
	for line := range strings.Lines(list) {
		id, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		ids.WriteString(id + "\n")
	}
	kinds, err := r.git(reads(ctx, ids.String()), r.path(f), "cat-file", "--batch-check")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(kinds) {
		is := strings.Fields(line)
		if len(is) != 3 || is[1] != "blob" {
			continue
		}
		if size, err := strconv.Atoi(is[2]); err == nil && size < largestPointer {
			small.WriteString(is[0] + "\n")
		}
	}
	texts, err := r.git(reads(ctx, small.String()), r.path(f), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for texts != "" {
		head, rest, _ := strings.Cut(texts, "\n")
		is := strings.Fields(head)
		if len(is) != 3 {
			return nil, errors.New("git gave a file in a way that isn't known")
		}
		size, err := strconv.Atoi(is[2])
		if err != nil || size >= len(rest) {
			return nil, errors.New("git gave a file in a way that isn't known")
		}
		if found := pointer.FindStringSubmatch(rest[:size]); found != nil {
			files = append(files, found[1])
		}
		texts = rest[size+1:]
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// sendLarge sends files of Git LFS that large got. Only the address decides where to, and nothing that the repository says.
func (r *Remotes) sendLarge(ctx context.Context, f *repository, to string, files []string) error {
	for some := range slices.Chunk(files, 200) { // a command can't be longer than 32 KB on Windows
		if _, err := r.out(ctx, r.path(f), "https:http:ssh", append([]string{"-c", "lfs.storage=" + filepath.Join(r.path(f), "lfs"), "lfs", "push", "--object-id", to}, some...)...); err != nil {
			return fmt.Errorf("nothing was pushed: the files of Git LFS couldn't be sent: %w", err)
		}
	}
	return nil
}

func hasSum(file, sum string) bool {
	in, err := os.Open(file)
	if err != nil {
		return false
	}
	defer in.Close()
	is := sha256.New()
	_, err = io.Copy(is, in)
	return err == nil && hex.EncodeToString(is.Sum(nil)) == sum
}
