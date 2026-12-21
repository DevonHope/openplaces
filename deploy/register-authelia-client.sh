#!/usr/bin/env bash
# Registers the OpenPlaces sign-in sidecar (openplaces-auth) as an OIDC client in Authelia
# (one-time). Run as a user who can write Authelia's configuration (often root):
#   sudo AUTHELIA_CONFIG=/path/to/authelia/configuration.yml ./deploy/register-authelia-client.sh
# Reads PUBLIC_URL, OIDC_CLIENT_ID and OIDC_CLIENT_SECRET from ../.env. Backs up
# configuration.yml, inserts the client before the 'definitions:' section, and drops
# an access_control rule for the site's own domain if one exists: with OIDC the
# reverse proxy does no forward-auth, so the client's authorization_policy applies.
# Then validates the result inside the Authelia container and restarts Authelia.
# Optional: AUTHELIA_CONTAINER (default authelia), AUTHELIA_HEALTH (default
# http://127.0.0.1:9091/api/health).
set -euo pipefail
CONF=${AUTHELIA_CONFIG:?set AUTHELIA_CONFIG to the path of the Authelia configuration.yml}
CONTAINER=${AUTHELIA_CONTAINER:-authelia}
HEALTH=${AUTHELIA_HEALTH:-http://127.0.0.1:9091/api/health}
HERE=$(cd "$(dirname "$0")" && pwd)
ENV_FILE="$HERE/../.env"
STAGED="$(dirname "$CONF")/configuration.yml.openplaces-staged"
env_value() { grep "^$1=" "$ENV_FILE" | tail -1 | cut -d= -f2-; }
PUBLIC_URL=$(env_value PUBLIC_URL); PUBLIC_URL=${PUBLIC_URL%/}
CLIENT_ID=$(env_value OIDC_CLIENT_ID); CLIENT_ID=${CLIENT_ID:-openplaces}
SECRET=$(env_value OIDC_CLIENT_SECRET)
[ -n "$PUBLIC_URL" ] && [ -n "$SECRET" ] || { echo "PUBLIC_URL and OIDC_CLIENT_SECRET must be set in $ENV_FILE"; exit 1; }
if grep -q "client_id: '$CLIENT_ID'" "$CONF"; then echo "$CLIENT_ID is already registered in Authelia."; exit 0; fi
HASH=$(docker exec "$CONTAINER" authelia crypto hash generate pbkdf2 --variant sha512 --password "$SECRET" | sed -n 's/^Digest: //p')
[ -n "$HASH" ] || { echo "could not hash the client secret"; exit 1; }
BACKUP="$CONF.bak-openplaces-$(date +%Y%m%d-%H%M%S)"
cp -p "$CONF" "$BACKUP"
python3 - "$CONF" "$HASH" "$STAGED" "$CLIENT_ID" "$PUBLIC_URL" <<'EOF'
import re, sys
conf, digest, staged, client_id, public_url = sys.argv[1:]
host = public_url.split("://", 1)[1].split("/", 1)[0]
s = open(conf).read()
# A two-line forward-auth rule for this host, e.g. - domain: "maps.example.org" / policy: one_factor
s, dropped = re.subn(r'\n    - domain: ["\']' + re.escape(host) + r'["\']\n      policy: \w+(?=\n)', "", s)
if dropped:
    print(f"Removed the forward-auth access rule for {host}.")
anchor = "\ndefinitions:"
assert s.count(anchor) == 1, "could not find the 'definitions:' section"
block = f"""      # OpenPlaces ({public_url}): oauth2-proxy sidecar openplaces-auth.
      # Any Authelia user may sign in. Secret (plain): OIDC_CLIENT_SECRET in OpenPlaces' .env.
      - client_id: '{client_id}'
        client_name: 'OpenPlaces'
        client_secret: '{digest}'
        public: false
        authorization_policy: 'one_factor'
        require_pkce: true
        pkce_challenge_method: 'S256'
        redirect_uris:
          - '{public_url}/oauth2/callback'
        scopes: ['openid', 'profile', 'email', 'groups']
        token_endpoint_auth_method: 'client_secret_basic'
        consent_mode: 'implicit'
"""
head, tail = s.split(anchor)
open(staged, "w").write(head.rstrip("\n") + "\n" + block + anchor + tail)
EOF
if ! docker exec "$CONTAINER" authelia validate-config --config "/config/$(basename "$STAGED")"; then
  rm -f "$STAGED"; echo "Validation failed; configuration.yml is unchanged."; exit 1
fi
cat "$STAGED" > "$CONF" # keep owner and mode
rm -f "$STAGED"
docker restart "$CONTAINER" >/dev/null
for _ in $(seq 1 30); do
  if curl -fsS "$HEALTH" >/dev/null 2>&1; then echo "Authelia is back up with the $CLIENT_ID client. Backup: $BACKUP"; exit 0; fi
  sleep 2
done
echo "Authelia did not come back healthy. Restore with: cp -p '$BACKUP' '$CONF' && docker restart $CONTAINER"; exit 1
