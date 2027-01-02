package commands

import "testing"

func TestHub(t *testing.T) {
	for want, all := range map[string][]string{
		"merge": {
			"gh pr merge 5 --squash",
			"gh pr -R o/r merge 5",
			"gh pr --repo o/r merge 5",
			"gh -R o/r pr merge 5",
			"gh pr merge --repo=o/r -s 5",
			"gh api -X PUT repos/o/r/pulls/5/merge",
			"gh api -XPUT repos/o/r/pulls/5/merge",
			"gh api --method=put repos/o/r/pulls/5/merge",
			"gh api -X PUT repos/o/r/pulls/5/merge -f merge_method=squash",
			"gh api -X PUT 'repos/o/r/pulls/5/merge?merge_method=squash'",
			"gh api -X PUT repos/o/r/pulls/$n/merge",
			`gh api -X PUT "repos/o/r/pulls/$n/merge"`,
			`gh api -X PUT "$address"`,
			"gh api repos/o/r/merges -f base=main -f head=x",
			"gh api repos/o/r/merges --input a.json",
			`gh api graphql -f query='mutation { mergePullRequest(input: {pullRequestId: "x"}) { clientMutationId } }'`,
			`gh api graphql -f query='mutation { enablePullRequestAutoMerge(input: {pullRequestId: "x"}) { clientMutationId } }'`,
			`gh api graphql -fquery='mutation { mergeBranch(input: {}) { clientMutationId } }'`,
			"gh alias set m 'pr merge'",
			"glab mr merge 5",
			"glab mr accept 5",
			"glab api -X PUT projects/1/merge_requests/5/merge",
			"for n in 5 6; do gh pr merge $n; done",
		},
		"merge other": {"GH_REPO=o/r gh pr merge 5", `bash -c "gh pr merge $N --squash"`},
		"pr": {
			"gh pr create --fill",
			"gh pr -R o/r create --title x",
			"gh pr new --fill",
			"gh api repos/o/r/pulls -f title=x -f head=a -f base=main",
			"glab mr create --fill",
			"hub pull-request -m x",
		},
		"push other": {
			"gh api -X PATCH repos/o/r/git/refs/heads/main -f sha=abc",
			"gh api --method PATCH /repos/o/r/git/refs/heads/main -F force=true -f sha=x",
			"gh api -X PUT repos/o/r/contents/a.txt -f message=x -f content=eA==",
			"gh api -X DELETE repos/o/r/git/refs/heads/x",
			"gh api repos/o/r/merge-upstream -f branch=main",
			"gh repo sync o/r --branch main",
			"gh repo create x --source=. --push",
			`gh api graphql -f query='mutation { createCommitOnBranch(input: {}) { clientMutationId } }'`,
			`gh api graphql -f query='mutation { updateRefs(input: {}) { clientMutationId } }'`,
		},
		"push": {"hub push origin main"},
		"deploy other": {
			"gh release create v1",
			"gh release -R o/r create v1",
			"gh release upload v1 a.zip",
			"gh release edit v1 --draft=false",
			"gh workflow run deploy.yml",
			"gh workflow -R o/r run deploy.yml",
			"gh api -X POST repos/o/r/actions/workflows/deploy.yml/dispatches -f ref=main",
			"gh api repos/o/r/dispatches -f event_type=deploy",
			"gh api repos/o/r/releases -f tag_name=v1",
		},
		"other": {
			"gh",
			"gh pr list --state merged",
			"gh pr view 5 --json title",
			"gh pr -R o/r view 5",
			"gh pr comment 5 --body 'gh pr merge 5'",
			"gh pr create-x",
			"gh issue create --title merge --body 'git push'",
			"gh api repos/o/r/pulls/5",
			"gh api repos/o/r/pulls/5/merge",
			"gh api repos/o/r/contents/a.txt",
			"gh api repos/o/r/releases",
			"gh api -X GET search/issues -f q='repo:o/r merges'",
			"gh api repos/o/r/issues/5/comments -f body='see pulls/5/merge'",
			`gh api "repos/$R/issues/5/labels" -f 'labels[]=x'`,
			`gh api "$BASE/issues/5/comments" -f body=x`,
			`gh api graphql -f query='query { viewer { login } }'`,
			`gh api graphql -f query='query($o: String!) { repository(owner: $o) { pullRequests { nodes { merged } } } }' -f o=x`,
			"gh release list",
			"gh release download v1",
			"gh workflow list",
			"gh run watch 123",
			"gh repo clone a/b",
			"gh repo create x --private",
		},
	} {
		for _, command := range all {
			if got := Look(command).String(); got != want {
				t.Errorf("%q is %q, and not %q", command, got, want)
			}
		}
	}
}
