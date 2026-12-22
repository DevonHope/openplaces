# Setting up the repository

Steps for the maintainer, from a fresh local clone to a public GitHub repo that can't
leak private details. Run them in order: the leak checks have to be in place **before**
anything is pushed.

## 1. Local safety net (once per clone)

```bash
git config core.hooksPath .githooks          # pre-commit + pre-push leak checks
git config user.name  "<your GitHub login>"
git config user.email "<id>+<login>@users.noreply.github.com"   # GitHub → Settings → Emails
```

On the same page of GitHub, turn on **Keep my email addresses private**. Otherwise GitHub puts
your real address into every merge made on the site.

Then make `.private-patterns` (git-ignored) with one extended regex per line for
everything that identifies you or your server. Matching is case-insensitive, and what follows
a `#` is a comment:

```text
# .private-patterns: never committed
example-home\.net          # your domain(s)
/home/yourname             # your home path
198\.51\.100\.7            # your public IP
100\.101\.102\.103         # your VPN/tailnet addresses
your real name
you@your-mail\.example     # your real e-mail
your city                  # if you don't want it public
```

Test the checks:

```bash
scripts/check-leaks.sh --all        # the whole history so far
echo "PUBLIC_URL=https://example-home.net" > leak-test.txt && git add leak-test.txt
git commit -m test                  # must be refused
git rm --cached -q leak-test.txt && rm leak-test.txt
```

Site settings never go in tracked files. They belong in git-ignored files:
`.env` (secrets and URLs), `compose.override.yaml` (host extras), `LOCAL.md` (notes).

## 2. Create the GitHub repository

Create it **private** first, push, check, then make it public:

```bash
gh repo create <login>/openplaces --private --source . --remote origin \
  --description "Free, open-source maps app for Android with a self-hosted places server"
git push -u origin main
```

On GitHub, look through the files once and check that **Actions → CI** is green.
The `leaks` job scans the whole history with gitleaks and the built-in rules.

## 3. Go public

```bash
gh repo edit <login>/openplaces --visibility public --accept-visibility-change-consequences
```

Set `SOURCE_URL=https://github.com/<login>/openplaces` in your `.env` and restart
(`docker compose up -d`) so the portal links to the source, as the AGPL expects.

## 4. Turn on GitHub's protections

Do this straight after going public. On GitHub's free plan, rulesets, CodeQL and secret
scanning only exist for public repositories.

```bash
scripts/github-hardening.sh <login>/openplaces
```

This turns on:

- Dependabot alerts and security PRs.
- Secret scanning with push protection.
- CodeQL.
- Private vulnerability reporting.
- A read-only default Actions token.
- A "Protect main" ruleset: no force-push or deletion, and changes go through pull requests with green CI.

After this, work on a branch and open PRs. `main` no longer takes direct pushes.

## 5. Releases

**Server image (for self-hosters):** tag a version and push the tag. The
`Release image` workflow builds amd64 and arm64 images and pushes them to
`ghcr.io/<login>/openplaces` and `…/openplaces-collector`.

```bash
git tag v0.1.0 && git push origin v0.1.0
```

After the first image is pushed, set the package to public: GitHub → your profile →
Packages → openplaces → Package settings → Change visibility.

**Android app:** builds and signing happen on your machine, so the signing key never
goes to GitHub:

```bash
scripts/release-app.sh            # builds, publishes to your portal, makes GitHub release app-vX.Y.Z
```

Raise `versionCode` and `versionName` in `android/app/build.gradle.kts` before each app
release. Back up the signing key (`~/.config/openplaces/keystore`). Without it, phones
refuse updates.

## 6. Day to day

- Dependabot PRs arrive weekly. CI must pass before merging.
- If a check ever blocks a commit, move the value into `.env` or `LOCAL.md` instead of
  bypassing the hook. If something private does get pushed, treat it as leaked:
  rotate secrets first, then clean the history.
