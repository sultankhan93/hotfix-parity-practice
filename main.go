// main.go is the entry point for the hotfix-parity CLI.
//
// hotfix-parity checks whether hotfixes merged into GitFlow-style patch
// branches (e.g. hotfix/2.0.1, hotfix/2.0.2) have also landed on an
// in-flight release branch (e.g. release/3.0).
//
// This assumes standard GitFlow naming:
//   release/<version>   e.g. release/2.0, release/3.0
//   hotfix/<version>    e.g. hotfix/2.0.1, hotfix/2.0.2, hotfix/2.0.3
//   v<version>          tags, e.g. v2.0.0, v2.0.1
//
// Hotfix branches are auto-discovered from the repo by matching the
// -hotfix-prefix pattern against all branches — nobody has to type
// branch names by hand, which is the whole point (the CTO's objection
// was that manual tracking doesn't scale across many concurrent releases).
//
// It does NOT diff code. It compares by:
//   1. Commit SHA presence (direct match, e.g. if 3.0 was branched after the fix)
//   2. Cherry-pick footer ("(cherry picked from commit <sha>)") in 3.0's commit messages
//   3. Merged PR number linkage, as a fallback signal when SHAs diverge
//      (rebases, squash-merges, etc. change SHAs)
//
// Usage:
//   export GITHUB_TOKEN=ghp_xxx
//   go run main.go \
//     -owner myorg -repo myservice \
//     -base release/2.0 \
//     -target release/3.0 \
//     -hotfix-prefix hotfix/2.0.
//
// Exit code 0 = full parity, 1 = gaps found, 2 = error.

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"

	"github.com/google/go-github/v62/github"
	"golang.org/x/oauth2"
)

// Result of checking a single hotfix commit against the target branch.
type checkResult struct {
	SHA        string
	Message    string
	Branch     string // which hotfix branch it came from
	PRNumber   int    // 0 if unknown
	FoundIn3_0 bool
	MatchedBy  string // "direct-sha", "cherry-pick-footer", "pr-title", or ""
}

var cherryPickRe = regexp.MustCompile(`\(cherry picked from commit ([0-9a-f]{7,40})\)`)

func main() {
	owner := flag.String("owner", "", "GitHub org/owner")
	repo := flag.String("repo", "", "GitHub repo name")
	target := flag.String("target", "", "in-flight release branch, e.g. release/3.0")
	base := flag.String("base", "", "release branch the hotfixes were cut from, e.g. release/2.0")
	hotfixPrefix := flag.String("hotfix-prefix", "", "branch name prefix to auto-discover hotfix branches, e.g. hotfix/2.0.")
	flag.Parse()

	if *owner == "" || *repo == "" || *target == "" || *base == "" || *hotfixPrefix == "" {
		fmt.Println("missing required flags. see -h")
		os.Exit(2)
	}

	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		log.Fatal("GITHUB_TOKEN env var not set")
	}

	ctx := context.Background()
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	client := github.NewClient(oauth2.NewClient(ctx, ts))

	// Step 0: auto-discover hotfix branches instead of requiring them to be typed in.
	hotfixBranches, err := discoverBranches(ctx, client, *owner, *repo, *hotfixPrefix)
	if err != nil {
		log.Fatalf("error discovering hotfix branches: %v", err)
	}
	if len(hotfixBranches) == 0 {
		fmt.Printf("no branches found matching prefix %q — nothing to check\n", *hotfixPrefix)
		return
	}
	fmt.Printf("discovered %d hotfix branch(es): %s\n\n", len(hotfixBranches), strings.Join(hotfixBranches, ", "))

	// Step 1: collect the unique commits that each hotfix branch added on top of base.
	var allCommits []checkResult
	for _, hb := range hotfixBranches {
		commits, err := commitsUniqueToBranch(ctx, client, *owner, *repo, *base, hb)
		if err != nil {
			log.Fatalf("error comparing %s vs %s: %v", hb, *base, err)
		}
		for _, c := range commits {
			allCommits = append(allCommits, checkResult{
				SHA:      c.GetSHA(),
				Message:  c.GetCommit().GetMessage(),
				Branch:   hb,
				PRNumber: extractPRNumber(c.GetCommit().GetMessage()),
			})
		}
	}

	if len(allCommits) == 0 {
		fmt.Println("no hotfix commits found on the given branches — nothing to check")
		return
	}

	// Step 2: pull target branch commit history once (SHAs + messages) for lookup.
	var targetCommits []*github.RepositoryCommit
	targetCommits, err = listAllCommits(ctx, client, *owner, *repo, *target)
	if err != nil {
		log.Fatalf("error listing commits on %s: %v", *target, err)
	}

	targetSHAs := map[string]bool{}
	targetCherryPicks := map[string]bool{} // original SHAs referenced by cherry-pick footers in target
	targetPRNumbers := map[int]bool{}

	for _, tc := range targetCommits {
		targetSHAs[tc.GetSHA()] = true
		msg := tc.GetCommit().GetMessage()
		if m := cherryPickRe.FindStringSubmatch(msg); m != nil {
			targetCherryPicks[m[1]] = true
			// also register short-SHA form
			if len(m[1]) > 7 {
				targetCherryPicks[m[1][:7]] = true
			}
		}
		if pr := extractPRNumber(msg); pr != 0 {
			targetPRNumbers[pr] = true
		}
	}

	// Step 3: check each hotfix commit against target signals.
	var missing []checkResult
	for i := range allCommits {
		c := &allCommits[i]
		switch {
		case targetSHAs[c.SHA]:
			c.FoundIn3_0 = true
			c.MatchedBy = "direct-sha"
		case targetCherryPicks[c.SHA] || targetCherryPicks[c.SHA[:min(7, len(c.SHA))]]:
			c.FoundIn3_0 = true
			c.MatchedBy = "cherry-pick-footer"
		case c.PRNumber != 0 && targetPRNumbers[c.PRNumber]:
			c.FoundIn3_0 = true
			c.MatchedBy = "pr-title"
		default:
			missing = append(missing, *c)
		}
	}

	// Step 4: report.
	fmt.Printf("Checked %d hotfix commits across %d branch(es) against %s\n\n", len(allCommits), len(hotfixBranches), *target)
	for _, c := range allCommits {
		status := "MISSING"
		if c.FoundIn3_0 {
			status = "OK (" + c.MatchedBy + ")"
		}
		fmt.Printf("[%s] %s  %s  %s\n", status, c.SHA[:7], c.Branch, firstLine(c.Message))
	}

	if len(missing) == 0 {
		fmt.Println("\nAll hotfixes are present in", *target)
		return
	}

	fmt.Printf("\n%d hotfix commit(s) NOT found in %s:\n", len(missing), *target)
	for _, c := range missing {
		fmt.Printf("  - %s (%s) — %s\n", c.SHA[:7], c.Branch, firstLine(c.Message))
	}
	os.Exit(1)
}

// discoverBranches lists all branches in the repo whose name starts with
// the given prefix (e.g. "hotfix/2.0." matches hotfix/2.0.1, hotfix/2.0.2, ...).
// This replaces manually typing branch names, so parity checks scale
// automatically as new hotfixes are cut.
func discoverBranches(ctx context.Context, client *github.Client, owner, repo, prefix string) ([]string, error) {
	var matches []string
	opt := &github.BranchListOptions{ListOptions: github.ListOptions{PerPage: 100}}
	for {
		branches, resp, err := client.Repositories.ListBranches(ctx, owner, repo, opt)
		if err != nil {
			return nil, err
		}
		for _, b := range branches {
			if strings.HasPrefix(b.GetName(), prefix) {
				matches = append(matches, b.GetName())
			}
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return matches, nil
}

// commitsUniqueToBranch returns commits present on `head` but not on `base`,
// i.e. what CompareCommits calls "ahead" commits.
func commitsUniqueToBranch(ctx context.Context, client *github.Client, owner, repo, base, head string) ([]*github.RepositoryCommit, error) {
	comparison, _, err := client.Repositories.CompareCommits(ctx, owner, repo, base, head, nil)
	if err != nil {
		return nil, err
	}
	return comparison.Commits, nil
}

// listAllCommits paginates through all commits on a branch.
// For large repos, consider narrowing with a `Since` date instead of full history.
func listAllCommits(ctx context.Context, client *github.Client, owner, repo, branch string) ([]*github.RepositoryCommit, error) {
	var all []*github.RepositoryCommit
	opt := &github.CommitsListOptions{
		SHA:         branch,
		ListOptions: github.ListOptions{PerPage: 100},
	}
	for {
		commits, resp, err := client.Repositories.ListCommits(ctx, owner, repo, opt)
		if err != nil {
			return nil, err
		}
		all = append(all, commits...)
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return all, nil
}

var prNumRe = regexp.MustCompile(`#(\d+)`)

func extractPRNumber(msg string) int {
	m := prNumRe.FindStringSubmatch(strings.SplitN(msg, "\n", 2)[0])
	if m == nil {
		return 0
	}
	var n int
	fmt.Sscanf(m[1], "%d", &n)
	return n
}

func firstLine(s string) string {
	return strings.SplitN(s, "\n", 2)[0]
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
