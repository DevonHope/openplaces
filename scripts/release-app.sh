#!/usr/bin/env bash
# Releases the Android app:
#  1. builds and signs it on this machine (android/build.sh; the key stays here),
#  2. publishes it to this server's portal ($DATA_PATH/downloads), so phones offer the update,
#  3. if the repo has a GitHub remote, tags app-v<version> and makes a GitHub release with the APK.
# Raise versionCode and versionName in android/app/build.gradle.kts first.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

[[ -z "$(git status --porcelain)" ]] || { echo "Commit your changes first: a release must match a commit." >&2; exit 1; }
version=$(sed -n 's/.*versionName = "\(.*\)"/\1/p' android/app/build.gradle.kts)
code=$(sed -n 's/.*versionCode = \([0-9]*\).*/\1/p' android/app/build.gradle.kts)
tag="app-v$version"

# DATA_PATH from .env, else ./data. A missing .env or line is fine (grep's failure must not end
# the script under pipefail).
data=$({ grep -E '^DATA_PATH=' .env 2>/dev/null || true; } | tail -1 | cut -d= -f2-)
data=${data:-./data}

# Phones only install a higher versionCode: refuse one that isn't above what is published.
published="$data/downloads/info.json"
if [[ -f "$published" ]]; then
  old=$(python3 -c 'import json,sys;print(int(json.load(open(sys.argv[1]))["versionCode"]))' "$published")
  if (( code <= old )); then
    echo "versionCode $code is not higher than the published $old: raise it in android/app/build.gradle.kts." >&2; exit 1
  fi
fi

remote=0
if git remote get-url origin >/dev/null 2>&1; then
  remote=1
  if git ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null 2>&1; then
    echo "$tag is already released: raise versionName and versionCode in android/app/build.gradle.kts." >&2; exit 1
  fi
fi

android/build.sh --publish "$data/downloads"

apk="android/dist/OpenPlaces-$version.apk"
sha=$(sha256sum "$apk" | cut -d' ' -f1)
cert=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["certSha256"])' android/dist/info.json)
echo "Published $apk to $data/downloads"

if [[ $remote == 1 ]]; then
  git tag -a "$tag" -m "OpenPlaces for Android $version"
  git push origin "$tag"
  gh release create "$tag" "$apk" --title "OpenPlaces $version for Android" --verify-tag --notes "$(cat <<NOTES
Android 8.0 or newer. Install the APK, then connect the app to your OpenPlaces server
from its portal (**Connect your phone**).

- APK SHA-256: \`$sha\`
- Signing certificate SHA-256: \`$cert\`

Updates install over this version only if the signing certificate matches.
NOTES
)"
else
  echo "No 'origin' remote yet: skipped the GitHub release (see docs/REPO_SETUP.md)."
fi
