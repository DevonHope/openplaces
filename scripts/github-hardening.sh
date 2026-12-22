#!/usr/bin/env bash
# Turns on GitHub's security features for the repo and protects main.
#   scripts/github-hardening.sh OWNER/REPO
# Needs the gh CLI signed in as an admin of the repo. Safe to run again.
set -euo pipefail
repo=${1:?usage: $0 OWNER/REPO}
api() { gh api -H "Accept: application/vnd.github+json" "$@" > /dev/null && echo "  ok: $*" | cut -c1-100; }

echo "Security features for $repo"
api -X PUT "repos/$repo/vulnerability-alerts"            # Dependabot alerts
api -X PUT "repos/$repo/automated-security-fixes"        # Dependabot security PRs
api -X PUT "repos/$repo/private-vulnerability-reporting" # "Report a vulnerability" button
gh api -X PATCH "repos/$repo" --input - > /dev/null <<'JSON' && echo "  ok: secret scanning + push protection"
{"security_and_analysis": {"secret_scanning": {"status": "enabled"},
                           "secret_scanning_push_protection": {"status": "enabled"}}}
JSON
api -X PATCH "repos/$repo/code-scanning/default-setup" -f state=configured -f query_suite=default # CodeQL

echo "Actions: read-only token by default, no PR approval by workflows"
api -X PUT "repos/$repo/actions/permissions/workflow" -f default_workflow_permissions=read -F can_approve_pull_request_reviews=false

echo "Ruleset 'Protect main': no force-push, no deletion, changes through PRs with green CI"
if gh api "repos/$repo/rulesets" --jq '.[].name' | grep -cx 'Protect main' >/dev/null; then
  echo "  already there"
else
  gh api -X POST "repos/$repo/rulesets" --input - > /dev/null <<'JSON' && echo "  ok: created"
{
  "name": "Protect main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
  "rules": [
    {"type": "deletion"},
    {"type": "non_fast_forward"},
    {"type": "pull_request", "parameters": {"required_approving_review_count": 0, "dismiss_stale_reviews_on_push": false,
      "require_code_owner_review": false, "require_last_push_approval": false, "required_review_thread_resolution": false}},
    {"type": "required_status_checks", "parameters": {"strict_required_status_checks_policy": false, "required_status_checks": [
      {"context": "No secrets or private details"}, {"context": "server"}, {"context": "android"}]}}
  ]
}
JSON
fi
echo "Done. Check Settings → Code security on GitHub."
