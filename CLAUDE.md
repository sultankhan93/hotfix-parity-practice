# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this tool does

`hotfix-parity` is a Go CLI that checks whether hotfixes merged into GitFlow-style patch branches (e.g. `hotfix/2.0.1`) have also landed on an in-flight release branch (e.g. `release/3.0`). It auto-discovers hotfix branches by prefix and matches commits using three signals: direct SHA, cherry-pick footer, and PR number.

## Commands

```bash
# Run
export GITHUB_TOKEN=ghp_xxx
go run main.go \
  -owner myorg -repo myservice \
  -base release/2.0 \
  -target release/3.0 \
  -hotfix-prefix hotfix/2.0.

# Build
go build -o hotfix-parity .

# Test (no tests exist yet)
go test ./...

# Lint
go vet ./...
```

## Architecture

Everything lives in `main.go` — a single-file CLI with no packages.

**Flow:**
1. `discoverBranches()` — paginates GitHub API to find branches matching `-hotfix-prefix`
2. `commitsUniqueToBranch()` — uses `CompareCommits` API to find commits on each hotfix branch not in `-base`
3. `listAllCommits()` — paginates all commits on `-target`, building three lookup maps:
   - `targetSHAs` — direct SHA match
   - `targetCherryPicks` — SHAs referenced by `(cherry picked from commit <sha>)` footers
   - `targetPRNumbers` — PR numbers from first line of commit messages (via `#NNN`)
4. Each hotfix commit is checked against those maps; unmatched commits are reported as missing

**Exit codes:** 0 = full parity, 1 = gaps found, 2 = error

**Auth:** `GITHUB_TOKEN` env var required (passed to `golang.org/x/oauth2`)
