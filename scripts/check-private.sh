#!/usr/bin/env bash
# Stop a commit that contains private data (addresses, hostnames, user names, keys).
# The list of patterns is local and never committed: .git/info/private-patterns
# (one extended regex per line, '#' for comments). Used as a git pre-commit hook.
set -euo pipefail
root="$(git rev-parse --show-toplevel)"
pat="$root/.git/info/private-patterns"
[ -s "$pat" ] || { echo "check-private: no $pat - create it before committing"; exit 1; }
tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT
grep -v -e '^#' -e '^[[:space:]]*$' "$pat" > "$tmp"
# staged files only (what is about to be committed)
found=0
while IFS= read -r -d '' f; do
  if git show ":$f" | grep -n -i -E -f "$tmp" > /dev/null; then
    echo "✗ private data in: $f"
    found=1
  fi
done < <(git diff --cached --name-only -z --diff-filter=ACMR)
# generic secrets in any project
if git diff --cached -U0 | grep -E '^\+' | grep -n -E 'BEGIN (OPENSSH|RSA|EC) PRIVATE KEY|bot[0-9]{8,}:[A-Za-z0-9_-]{30,}' > /dev/null; then
  echo "✗ something that looks like a private key or bot token"
  found=1
fi
[ "$found" = 0 ] && echo "✓ check-private: clean" || { echo "Commit stopped. Remove it, or fix the pattern list if this is a false alarm."; exit 1; }
