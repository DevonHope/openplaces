#!/usr/bin/env bash
# Stops private details and secrets from reaching this public repository.
#
#   scripts/check-leaks.sh --staged          what is about to be committed (pre-commit hook)
#   scripts/check-leaks.sh --range A..B      commits about to be pushed (pre-push hook)
#   scripts/check-leaks.sh --all             the whole history (CI)
#
# Three checks:
#  1. gitleaks: API keys, tokens, private keys, passwords (local binary, else Docker).
#  2. Your own private words: one extended regex per line in .private-patterns
#     (git-ignored, so the list itself is never published), e.g. your domain,
#     home path, LAN/VPN addresses, real name, e-mail. Case-insensitive.
#  3. Built-in patterns: private/VPN IP addresses (CIDR ranges like 10.0.0.0/8 are
#     fine), /home/<user> paths, and e-mail addresses other than example/noreply ones.
# Also refuses to commit with a git identity e-mail that isn't a noreply address.
#
# Skip gitleaks only (e.g. no Docker): SKIP_GITLEAKS=1. The other checks always run.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
GITLEAKS_IMAGE=ghcr.io/gitleaks/gitleaks:v8.30.1

mode=${1:---staged}
fail=0
red() { printf '\033[31m%s\033[0m\n' "$*" >&2; }
# What was found. Not on GitHub: the logs of a public repository are public.
show() {
  if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
    echo "  $(wc -l <<< "$1") found, not shown here. Run scripts/check-leaks.sh --all in your clone; if that finds nothing, it is in the merge commit GitHub made for a pull request, which carries the e-mail address of your account." >&2
  else
    head -5 <<< "$1" >&2
  fi
}

# ---- what to scan: added lines (and, for history, author/committer identities)
case "$mode" in
  --staged) log_args=() ;;
  --range)  read -r -a log_args <<< "${2:?--range needs A..B}" ;;
  --all)    log_args=(--all) ;;
  *) echo "usage: $0 --staged | --range A..B | --all" >&2; exit 2 ;;
esac
# Only added lines count, and of a history also what is written around the changes: names and
# addresses of authors, messages, branch, tag and file names. Merges are compared with their
# first parent. LC_ALL=C and grep -a: no line is skipped for its encoding.
export LC_ALL=C
plus() { awk '/^diff --git /{head=1} /^@@ /{head=0; next} !head && /^\+/{print substr($0, 2)}'; }
if [[ "$mode" == --staged ]]; then
  added=$(git diff --cached -U0 --no-color --text --diff-filter=ACMR | plus | tr -d '\0')
  around=$(git diff --cached --name-only --diff-filter=ACMR; git config user.name || true)
else
  added=$(git log -p -U0 --no-color --text --diff-merges=first-parent --format= "${log_args[@]}" | plus | tr -d '\0')
  around=$(git log --format='%an%n%ae%n%cn%n%ce%n%B' "${log_args[@]}"
    git log --name-only --diff-filter=ACMR --diff-merges=first-parent --format= "${log_args[@]}" | sort -u
    [[ "$mode" != --all ]] || git for-each-ref --format='%(refname:short)%0a%(contents)' refs/tags refs/heads
    git branch --show-current)
fi
added+=$'\n'"$around"

# Photos and videos say where they were taken. Test files with made-up places are listed here.
known='^server/internal/media/testdata/'
if [[ "$mode" == --staged ]]; then files=$(git diff --cached --name-only --diff-filter=ACMR); rev=; else files=$(git log --name-only --diff-filter=ACMR --format= "${log_args[@]}" | sort -u); rev=HEAD; fi
while IFS= read -r f; do
  [[ "$f" =~ $known ]] && continue
  if git show "$rev:$f" 2>/dev/null | grep -acE 'Exif|GPS(Lat|Lon)|com\.apple\.quicktime|ns\.adobe\.com/xap' >/dev/null; then # -c: reads to the end
    red "Picture or video with details about where or how it was taken: $f"; fail=1
  fi
done < <(printf '%s\n' "$files" | grep -iE '\.(jpe?g|png|webp|heic|gif|tiff?|mp4|mov|webm)$' || true)

# ---- 2. private words
# A linked worktree uses the list of the main one.
patterns=.private-patterns
[[ -f $patterns ]] || patterns=$(git rev-parse --path-format=absolute --git-common-dir)/../.private-patterns
if [[ -f $patterns ]]; then
  while IFS= read -r pat; do
    pat=$(sed -E 's/(^|[[:space:]]+)#.*$//; s/[[:space:]]+$//' <<< "$pat")
    [[ -z "$pat" ]] && continue
    if hits=$(printf '%s\n' "$added" | grep -ainE -- "$pat"); then
      red "Private pattern '$pat' found:"; show "$hits"; fail=1
    fi
  done < "$patterns"
elif [[ "$mode" != --all ]]; then
  red "No .private-patterns file: put your domain, home path, addresses and name in it (see docs/REPO_SETUP.md)."; fail=1
fi

# ---- 3. built-in patterns (ignore lines that are clearly examples)
ip='(10\.[0-9]{1,3}|192\.168|172\.(1[6-9]|2[0-9]|3[01])|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7]))\.[0-9]{1,3}\.[0-9]{1,3}'
# 10.0.2.2 is the Android emulator's fixed alias for its host machine, not a real address.
if hits=$(printf '%s\n' "$added" | sed 's/10\.0\.2\.2//g' | grep -anE "(^|[^0-9.])$ip(\.?([^0-9./]|$)|/(3[0-2]|[^0-9]|$))"); then
  red "Private or VPN IP address found (use 192.0.2.x / 198.51.100.x / 203.0.113.x in examples):"; show "$hits"; fail=1
fi
if hits=$(printf '%s\n' "$added" | grep -anE '/home/[a-z_][a-z0-9_-]*' | grep -vE '/home/(user|you|yourname|runner|nonroot|example)\b'); then
  red "Home directory path found:"; show "$hits"; fail=1
fi
email='[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'
if hits=$(printf '%s\n' "$added" | grep -anoE "$email" | grep -viE '@(([a-z0-9-]+\.)*example\.(com|org|net)|users\.noreply\.github\.com|anthropic\.com|localhost)$|:support@github\.com$|noreply@|@[^:]*\.(png|jpe?g|svg|webp)$|^[0-9]+:git@github\.com$'); then
  red "E-mail address found (only example.* and noreply addresses may be committed):"; show "$hits"; fail=1
fi

# ---- identity of the commit being made
if [[ "$mode" == --staged ]]; then
  me=$(git config user.email || true)
  if [[ ! "$me" =~ noreply ]]; then
    red "git user.email is '$me'. Use your GitHub noreply address in this repo:"
    echo "  git config user.email <id>+<login>@users.noreply.github.com" >&2; fail=1
  fi
fi

# ---- 1. gitleaks
if [[ "${SKIP_GITLEAKS:-}" != 1 ]]; then
  case "$mode" in
    --staged) args=(git --pre-commit --staged) ;;
    --range)  args=(git "--log-opts=${log_args[*]}") ;;
    --all)    args=(git "--log-opts=--all") ;;
  esac
  args+=(--no-banner --no-color --redact --config .gitleaks.toml)
  tmp=$(mktemp); trap 'rm -f "$tmp"' EXIT
  if command -v gitleaks >/dev/null; then
    gitleaks "${args[@]}" . 2> >(tee "$tmp" >&2) || { red "gitleaks found a secret (see above)."; fail=1; }
    if grep -q ' ERR ' "$tmp"; then red "gitleaks could not scan (see ERR above)."; fail=1; fi
  elif command -v docker >/dev/null; then
    # Mount the work tree and the shared .git at their real paths, so linked worktrees resolve too.
    common=$(cd "$(git rev-parse --git-common-dir)" && pwd)
    docker run --rm -v "$PWD:$PWD:ro" -v "$common:$common:ro" -w "$PWD" --user "$(id -u):$(id -g)" -e HOME=/tmp \
      -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0='*' \
      "$GITLEAKS_IMAGE" "${args[@]}" "$PWD" >&2 2> >(tee "$tmp" >&2) || { red "gitleaks found a secret (see above)."; fail=1; }
    # gitleaks can report "no leaks" after failing to read git; treat any ERR line as a failure.
    if grep -q ' ERR ' "$tmp"; then red "gitleaks could not scan (see ERR above)."; fail=1; fi
  else
    red "gitleaks is not installed and Docker is unavailable. Install gitleaks, or set SKIP_GITLEAKS=1 to skip only that check."; fail=1
  fi
fi

if [[ $fail != 0 ]]; then
  red "Refusing: fix the lines above (or move them into a git-ignored file such as .env or LOCAL.md)."
  exit 1
fi
