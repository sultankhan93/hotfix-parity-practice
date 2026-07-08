---
name: bug-fix
description: Use this skill whenever fixing a bug, investigating unexpected behavior, or addressing a reported issue. Triggers on phrases like "fix this bug", "something is broken", "this isn't working", "why does X happen", or any request to diagnose or repair incorrect behavior.
---

# Bug Fix

Before writing any fix, reproduce the bug end to end in the same way a real user would encounter it.

## Reproduction first

Run the tool or code the way a user actually runs it — with real flags, real environment variables, against a real repository. Do not shortcut by unit-testing a single function in isolation if the bug was reported from a full invocation.

For this project that means running `go run main.go` with actual GitHub credentials and a real repo, not mocking the GitHub client.

The reproduction is successful when you can observe the exact wrong behavior the bug describes. If you cannot reproduce it, say so before proceeding — a fix written without a confirmed repro is a guess.

## Then fix

Once you can reliably reproduce the failure, make the minimal change that corrects it. Verify the fix by running the same end-to-end invocation and confirming the wrong behavior is gone.
