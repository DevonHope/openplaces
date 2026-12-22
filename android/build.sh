#!/usr/bin/env bash
# Builds the OpenPlaces Android app in Docker: no local JDK or Android SDK needed.
#
#   ./build.sh                 lint, unit tests, then a signed dist/OpenPlaces-<version>.apk
#   ./build.sh --publish DIR   also put it in DIR as openplaces.apk + info.json (atomically);
#                              the OpenPlaces server serves those to phones as updates
#   ./build.sh --debug         lint, unit tests and an unsigned-key debug APK; needs no signing
#                              key or secrets at all (for CI)
#   ./build.sh --checksums     write gradle/verification-metadata.xml anew, after a dependency
#                              changed; look through the difference before committing it
#
# The release signing key is made on the first release build in $OPENPLACES_KEY_DIR (default
# ~/.config/openplaces/keystore), outside the repo. Keep it and back it up: Android only
# installs an update signed with the same key. Raise versionCode in app/build.gradle.kts for
# every release.
#
# Gradle (and every dependency and plugin it runs) never sees the key: the release APK is
# built unsigned, then signed by apksigner in a container of its own, with the key folder
# mounted read-only and no network.
set -euo pipefail
cd "$(dirname "$0")"

MODE=release
PUBLISH=""
case "${1:-}" in
  "") ;;
  --publish) PUBLISH=${2:?--publish needs a folder} ;;
  --debug) MODE=debug ;;
  --checksums) MODE=checksums ;;
  *) echo "usage: $0 [--publish DIR | --debug | --checksums]" >&2; exit 2 ;;
esac

IMAGE=openplaces-android-build
GRADLE_CACHE=${GRADLE_CACHE:-$HOME/.cache/openplaces-gradle}
KEY_DIR=${OPENPLACES_KEY_DIR:-$HOME/.config/openplaces/keystore}
mkdir -p "$GRADLE_CACHE" dist

docker build -q -t "$IMAGE" docker/ > /dev/null
run() {
  docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e GRADLE_USER_HOME=/gradle \
    -v "$PWD":/work -v "$GRADLE_CACHE":/gradle -w /work "$IMAGE" "$@"
}
# The only containers that see the key: no network, the key folder alone (read-only once made).
with_keys() {
  local mode=$1; shift
  docker run --rm --network none --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$KEY_DIR":/keys:"$mode" -v "$PWD/dist":/dist -w /dist "$IMAGE" "$@"
}

version=$(sed -n 's/.*versionName = "\(.*\)"/\1/p' app/build.gradle.kts)
code=$(sed -n 's/.*versionCode = \([0-9]*\).*/\1/p' app/build.gradle.kts)
TOOLS=/opt/android-sdk/build-tools/37.0.0

# The APK may ask for exactly these. ACCESS_NETWORK_STATE is for WorkManager: uploads wait for
# a network, and JobScheduler requires it for that constraint. AndroidX also declares (and uses)
# an app-private permission, <applicationId>.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION, which no
# other app can hold; it is allowed too.
check_permissions() {
  local apk=$1 want got
  want=$(printf '%s\n' android.permission.ACCESS_COARSE_LOCATION android.permission.ACCESS_FINE_LOCATION \
    android.permission.ACCESS_NETWORK_STATE android.permission.INTERNET android.permission.REQUEST_INSTALL_PACKAGES)
  got=$(run $TOOLS/aapt2 dump permissions "$apk" | sed -n "s/^uses-permission: name='\([^']*\)'.*/\1/p" \
    | grep -v '^app\.openplaces\.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION$' | sort -u)
  if [[ "$got" != "$want" ]]; then
    echo "APK permissions are not exactly the expected five:" >&2
    diff <(echo "$want") <(echo "$got") >&2 || true
    exit 1
  fi
}

if [[ $MODE == checksums ]]; then
  # With an empty cache: Gradle only lists what it downloads, and a filled one hides files that
  # a fresh machine needs. Emptied first, so that old versions don't stay on the list.
  GRADLE_CACHE=$(mktemp -d "$GRADLE_CACHE/checksums.XXXXXX")
  trap 'rm -rf "$GRADLE_CACHE"' EXIT
  python3 - gradle/verification-metadata.xml <<'PY'
import re, sys
text = open(sys.argv[1]).read()
open(sys.argv[1], "w").write(re.sub(r"<components>.*</components>", "<components/>", text, flags=re.S))
PY
  run gradle --no-daemon -q --write-verification-metadata sha256 \
    lintDebug testDebugUnitTest assembleDebug lintRelease assembleRelease
  echo "Wrote gradle/verification-metadata.xml. Look through it with git diff."
  exit 0
fi

if [[ $MODE == debug ]]; then
  run gradle --no-daemon -q lintDebug testDebugUnitTest assembleDebug
  apk="dist/OpenPlaces-$version-debug.apk"
  cp app/build/outputs/apk/debug/app-debug.apk "$apk"
  check_permissions "$apk"
  echo "Built $apk ($(( $(stat -c %s "$apk") / 1024 )) KB, debug: signed with a throwaway debug key, not for release)"
  exit 0
fi

mkdir -p "$KEY_DIR"
chmod 700 "$KEY_DIR"
if [[ ! -f "$KEY_DIR/keystore.properties" ]]; then
  pass=$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9')
  with_keys rw keytool -genkeypair -keystore /keys/release.jks -alias openplaces -keyalg RSA -keysize 3072 \
    -validity 10000 -storepass "$pass" -keypass "$pass" -dname "CN=OpenPlaces" > /dev/null
  printf 'storeFile=/keys/release.jks\nstorePassword=%s\nkeyAlias=openplaces\nkeyPassword=%s\n' "$pass" "$pass" > "$KEY_DIR/keystore.properties"
  chmod 600 "$KEY_DIR/keystore.properties" "$KEY_DIR/release.jks"
  echo "Made a new signing key in $KEY_DIR: back it up. Without it no phone will accept an update."
fi

run gradle --no-daemon -q lintRelease testDebugUnitTest assembleRelease

apk="dist/OpenPlaces-$version.apk"
cp app/build/outputs/apk/release/app-release-unsigned.apk dist/.unsigned.apk
# Passwords are read inside the container from the key folder and passed to apksigner by
# environment name, so they never show on a command line.
with_keys ro sh -ec '
  prop() { sed -n "s/^$1=//p" /keys/keystore.properties; }
  '"$TOOLS"'/zipalign -f -P 16 4 .unsigned.apk .aligned.apk
  KS_PASS=$(prop storePassword) KEY_PASS=$(prop keyPassword) '"$TOOLS"'/apksigner sign \
    --ks "$(prop storeFile)" --ks-key-alias "$(prop keyAlias)" --ks-pass env:KS_PASS --key-pass env:KEY_PASS \
    --v4-signing-enabled false --out .signed.apk .aligned.apk'
rm -f dist/.unsigned.apk dist/.aligned.apk
mv dist/.signed.apk "$apk"

# ---- checks: signed, aligned, and exactly the expected permissions
cert=$(run $TOOLS/apksigner verify --print-certs "$apk" | sed -n 's/.*certificate SHA-256 digest: //p' | head -1)
[[ -n "$cert" ]] || { echo "APK is not signed" >&2; exit 1; }
run $TOOLS/zipalign -c -P 16 4 "$apk" > /dev/null
check_permissions "$apk"

size=$(stat -c %s "$apk")
sha=$(sha256sum "$apk" | cut -d' ' -f1)
printf '{"app":"OpenPlaces","versionName":"%s","versionCode":%s,"size":%s,"sha256":"%s","certSha256":"%s","builtAt":"%s"}\n' \
  "$version" "$code" "$size" "$sha" "$cert" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > dist/info.json
echo "Built $apk ($((size / 1024)) KB), permissions OK, signing cert SHA-256 $cert"

if [[ -n "$PUBLISH" ]]; then
  mkdir -p "$PUBLISH"
  cp "$apk" "$PUBLISH/.openplaces.apk.tmp" && mv "$PUBLISH/.openplaces.apk.tmp" "$PUBLISH/openplaces.apk"
  cp dist/info.json "$PUBLISH/.info.json.tmp" && mv "$PUBLISH/.info.json.tmp" "$PUBLISH/info.json"
  echo "Published to $PUBLISH"
fi
