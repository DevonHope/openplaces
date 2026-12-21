# Security policy

## Reporting a vulnerability

Please report security problems privately through GitHub: open the repository's
**Security** tab and choose **Report a vulnerability**. Do not open a public issue.

Include what you found, how to reproduce it, and what an attacker could do with it.
You should get a reply within a week.

## Supported versions

Only the latest release (and `main`) is supported.

## Design notes for reviewers

- The server publishes no port of its own. Only the sign-in sidecar (oauth2-proxy)
  is published; the app trusts the signed-in-user header only from that sidecar's
  address (`AUTH_PROXY`) and only outside `/api/v1/`.
- `/api/v1/` is reachable without a session, by design, so phones can use it. It
  accepts only device tokens (`Authorization: Bearer op_…`, 256 random bits, stored
  as SHA-256), ignores identity headers, and is rate limited per token.
- Portal forms (make / revoke a device token) check the `Origin` header against
  `PUBLIC_URL`, and the session cookie is `SameSite=Lax`.
- Pages are served with a strict Content-Security-Policy (no inline script, no
  third-party script). Browser libraries are vendored at build time from a
  lockfile with integrity hashes.
- The collector runs the scraper and its browser as a normal user without capabilities. It
  shares only a Unix socket with the server, never the database. Search text is reduced to one
  plain line without links before it reaches the scraper.
- Imported links are reduced to absolute `http(s)` URLs, and the web map writes
  place data with `textContent`, never as HTML.
- Secrets (`OIDC_CLIENT_SECRET`, `COOKIE_SECRET`) live in `.env`, which is never
  committed. The Android signing key lives outside the repository.
