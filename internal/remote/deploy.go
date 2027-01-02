package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const (
	prodRef = "refs/deploys/prod"
	turnRef = "refs/deploys/prod-turn"
	mainRef = "refs/heads/main"
)

var ErrDeployConflict = errors.New("the production deploy turn changed")

var objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

type DeployHolder struct {
	SHA       string `json:"sha"`
	Host      string `json:"host"`
	StartedAt string `json:"startedAt"`
	Commit    string `json:"commit,omitempty"`
}

type DeployResult struct {
	Holder *DeployHolder `json:"holder,omitempty"`
	Commit string        `json:"commit,omitempty"`
}

// DeployRef is a read or one guarded production ref operation on a repository's origin.
type DeployRef struct {
	Exact, Folder string
	Write         bool
	Do            func(context.Context) (DeployResult, error)
}

func (r *Remotes) Deploy(ctx context.Context, path, operation, oid string) (DeployRef, error) {
	ref := turnRef
	switch operation {
	case "record", "read-prod":
		ref = prodRef
	case "acquire", "release", "read-turn":
	default:
		return DeployRef{}, errors.New("unknown production deploy ref operation")
	}
	write := operation != "read-prod" && operation != "read-turn"
	if write && !validOID(oid) || !write && oid != "" {
		return DeployRef{}, errors.New("deploy ref writes take one complete commit ID and reads take none")
	}
	f, a, err := r.find(ctx, path, "origin")
	if err != nil {
		return DeployRef{}, err
	}
	if write && (f.format == "sha1") != (len(oid) == 40) {
		return DeployRef{}, errors.New("the commit ID doesn't match this repository's object format")
	}
	command := []string{"outpost", "deploy-ref", operation}
	if write {
		command = append(command, oid)
	}
	needs := &use{permission: protocol.AskedPushMain, folder: f.path, exact: func(address string) string {
		return quoted(command) + " (" + quoted([]string{address}) + ", " + ref + ")"
	}}
	to := a.push
	inside := r.inside(ctx, f, a.push)
	if write { // what is asked about is where it goes
		to, err = r.reach(inside, a.push, needs, func(at string) error {
			_, err := r.deployRefID(inside, at, ref)
			return err
		})
		if err != nil {
			return DeployRef{}, err
		}
	}
	return DeployRef{Exact: needs.exact(shown(to)), Folder: f.path, Write: write, Do: func(ctx context.Context) (DeployResult, error) {
		ctx = same(ctx, inside)
		r.mu.Lock()
		defer r.mu.Unlock()
		// The folder and address can have changed while the person was asked.
		current, addresses, err := r.find(ctx, path, "origin")
		if err != nil {
			return DeployResult{}, err
		}
		if f.git != current.git || !os.SameFile(f.is, current.is) || a != addresses {
			return DeployResult{}, errors.New("the repository or origin changed while this operation was being allowed")
		}
		switch operation {
		case "read-prod":
			var commit string
			_, err := r.reach(ctx, a.push, needs, func(at string) (err error) {
				commit, err = r.deployRefID(ctx, at, prodRef)
				return err
			})
			return DeployResult{Commit: commit}, err
		case "read-turn":
			var holder *DeployHolder
			_, err := r.reach(ctx, a.push, needs, func(at string) (err error) {
				holder, err = r.deployHolder(ctx, f, at)
				return err
			})
			return DeployResult{Holder: holder}, err
		case "record":
			return DeployResult{}, r.recordDeploy(ctx, f, to, oid)
		default:
			return DeployResult{}, r.changeDeployTurn(ctx, f, to, operation, oid)
		}
	}}, nil
}

func validOID(s string) bool { return objectID.MatchString(s) && strings.Trim(s, "0") != "" }

func (r *Remotes) deployRefID(ctx context.Context, address, ref string) (string, error) {
	out, err := r.out(ctx, "", "https:http:ssh", "ls-remote", "--refs", "--", address, ref)
	if err != nil || out == "" {
		return "", err
	}
	oid, name, _ := strings.Cut(strings.TrimSpace(out), "\t")
	if name != ref || !validOID(oid) {
		return "", fmt.Errorf("origin gave an invalid result for %s", ref)
	}
	return oid, nil
}

func (r *Remotes) fetchDeployRef(ctx context.Context, repo, address, ref, to string) error {
	_, err := r.out(ctx, repo, "https:http:ssh", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--", address, "+"+ref+":"+to)
	return err
}

func (r *Remotes) deployHolder(ctx context.Context, f *repository, address string) (*DeployHolder, error) {
	oid, err := r.deployRefID(ctx, address, turnRef)
	if err != nil || oid == "" {
		return nil, err
	}
	repo, err := r.apartFor(ctx, f)
	if err != nil {
		return nil, err
	}
	const local = "refs/agent/deploy-turn"
	if err := r.fetchDeployRef(ctx, repo, address, turnRef, local); err != nil {
		if actual, readErr := r.deployRefID(ctx, address, turnRef); readErr == nil && actual == "" {
			return nil, nil // the holder released the turn during the read
		}
		return nil, err
	}
	fetched, err := r.git(ctx, repo, "rev-parse", "--verify", local)
	if err != nil {
		return nil, err
	}
	oid = strings.TrimSpace(fetched)
	shown, err := r.git(ctx, repo, "show", "-s", "--format=%cI%n%B", local)
	if err != nil {
		return nil, err
	}
	committedAt, message, hasMessage := strings.Cut(shown, "\n")
	if !hasMessage || !validOID(oid) {
		return nil, errors.New("the production deploy turn doesn't have a commit")
	}
	return readDeployHolder(oid, committedAt, message), nil
}

func readDeployHolder(oid, committedAt, message string) *DeployHolder {
	holder := &DeployHolder{SHA: oid, Host: "unknown", StartedAt: committedAt}
	var metadata struct{ Host, StartedAt, Commit string }
	if json.Unmarshal([]byte(message), &metadata) == nil {
		if metadata.Host != "" {
			holder.Host = metadata.Host
		}
		if metadata.StartedAt != "" {
			holder.StartedAt = metadata.StartedAt
		}
		holder.Commit = metadata.Commit
	}
	return holder
}

func (r *Remotes) recordDeploy(ctx context.Context, f *repository, address, oid string) error {
	repo, err := r.apartFor(ctx, f)
	if err != nil {
		return err
	}
	r.take(ctx, repo, f, "+refs/remotes/origin/main:refs/agent/had") // so that not all of it comes from the remote. Without it, all does
	const local = "refs/agent/deploy-main"
	if err := r.fetchDeployRef(ctx, repo, address, mainRef, local); err != nil {
		return err
	}
	if !r.isDeployCommit(ctx, repo, oid) {
		return errors.New("the deploy record needs a commit")
	}
	if _, err := r.git(ctx, repo, "merge-base", "--is-ancestor", oid, local); err != nil {
		return errors.New("this commit is not on main on origin")
	}
	_, err = r.pushDeployRef(ctx, repo, address, oid+":"+prodRef, "")
	return err
}

func (r *Remotes) changeDeployTurn(ctx context.Context, f *repository, address, operation, oid string) error {
	current, err := r.deployRefID(ctx, address, turnRef)
	if err != nil {
		return err
	}
	source, expected := "", oid
	if operation == "acquire" {
		source, expected = oid, ""
		if current != "" {
			return ErrDeployConflict
		}
	} else {
		if current == "" {
			return nil
		}
		if current != oid {
			return ErrDeployConflict
		}
	}

	repo, err := r.apartFor(ctx, f)
	if err != nil {
		return err
	}
	if source != "" {
		if _, err := r.take(ctx, repo, f, oid); err != nil {
			return err
		}
		if err := r.checkDeployHolder(ctx, repo, oid); err != nil {
			return err
		}
	}
	out, err := r.pushDeployRef(ctx, repo, address, source+":"+turnRef, "--force-with-lease="+turnRef+":"+expected)
	if err != nil {
		current, readErr := r.deployRefID(ctx, address, turnRef)
		if readErr == nil && current != expected {
			if operation == "release" && current == "" {
				return nil
			}
			if operation == "release" || current != source || strings.Contains(out, "\n!\t") {
				return ErrDeployConflict
			}
		}
		for line := range strings.Lines(out) {
			_, result, _ := strings.Cut(line, "\t")
			_, reason, _ := strings.Cut(result, "\t")
			if reason == "[rejected] (stale info)" {
				return ErrDeployConflict
			}
		}
		return err
	}
	if operation != "acquire" {
		return nil
	}
	for line := range strings.Lines(out) {
		flag, status, _ := strings.Cut(line, "\t")
		refspec, _, _ := strings.Cut(status, "\t")
		if refspec == source+":"+turnRef {
			switch flag {
			case "*":
				return nil // Git confirms it created the ref.
			case "=":
				return ErrDeployConflict // Git skips the lease for an up-to-date ref.
			}
		}
	}
	return errors.New("Git couldn't confirm that it created the production deploy turn")
}

func (r *Remotes) checkDeployHolder(ctx context.Context, repo, oid string) error {
	if !r.isDeployCommit(ctx, repo, oid) {
		return errors.New("the deploy turn needs a commit")
	}
	tree, err := r.git(ctx, repo, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return err
	}
	raw, err := r.git(ctx, repo, "cat-file", "commit", oid)
	if err != nil {
		return err
	}
	headers, _, _ := strings.Cut(raw, "\n\n")
	if !strings.HasPrefix(headers, "tree "+tree) || strings.Contains(headers, "\nparent ") {
		return errors.New("the deploy turn commit needs an empty tree and no parents")
	}
	return nil
}

func (r *Remotes) isDeployCommit(ctx context.Context, repo, oid string) bool {
	commit, err := r.git(ctx, repo, "rev-parse", "--verify", oid+"^{commit}")
	return err == nil && strings.TrimSpace(commit) == oid
}

func (r *Remotes) pushDeployRef(ctx context.Context, repo, address, refspec, lease string) (string, error) {
	push := []string{"-c", "push.followTags=false", "push", "--porcelain", "--no-verify", "--recurse-submodules=no"}
	if lease != "" {
		push = append(push, lease)
	}
	return r.out(ctx, repo, "https:http:ssh", append(push, "--", address, refspec)...)
}
