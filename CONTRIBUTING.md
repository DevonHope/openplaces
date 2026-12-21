# Contributing

Thanks for helping. A few rules keep this public repository safe and small.

1. **Turn on the hooks** after cloning: `git config core.hooksPath .githooks`. They block
   commits that contain secrets, private IP addresses, home paths or real e-mail
   addresses. Commit with your GitHub noreply address.
2. **Never commit data.** No scraped places, databases, APKs or keys. `.gitignore` covers
   the usual paths; test fixtures must be made up (example.com, Springfield, 555 numbers).
3. **Replace, don't stack.** Change code in place and delete what it replaces. No dead
   fallback paths or feature flags for old behaviour.
4. **No polling.** Clients fetch on user actions or events (camera stops, app launch).
   If something must update live, push it from the server (SSE/WebSocket).
5. **Tests.** `cd server && go test ./...` and `android/build.sh --debug` must pass.
   CI runs both, plus the leak checks over the whole history.

Report security problems privately: see [SECURITY.md](SECURITY.md).
