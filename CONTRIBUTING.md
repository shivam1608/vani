# Contributing to Vani

Thanks for taking an interest in Vani. This project is an educational,
self-hosted JioFiber SIP bridge, and contributions that make it more reliable,
safer, better documented, or easier to understand are welcome.

## Project scope

Vani is JioFiber-first. It was built around the Jio router and IMS behaviour
available at home, and other provider integrations are not implemented.

- Keep the public API Twilio-compatible under `/v1`.
- Keep routing rules structured and GUI-editable.
- Keep TTS local and Piper-based.
- Do not commit credentials, recordings, databases, `master.key`, OTP sessions,
  or real phone numbers.
- Use a line you own and follow your provider's terms. Vani is not a
  production-ready carrier replacement.

For a large feature or a change to routing, media, or the public API, open an
issue first so the approach can be discussed before implementation.

## Development setup

Requirements:

- Go 1.26+
- Node.js 22+ and npm
- Docker Engine with Compose for the full stack
- Linux and a JioFiber connection for live call testing

Install dependencies and run the local services:

```bash
# Backend
cd backend
go run ./cmd/vanid

# Dashboard dev server
cd app
npm ci
npm run dev

# Static site
cd web
npm ci
npm run dev
```

The dashboard proxies `/api` and `/v1` to `http://localhost:8080`. The first
run creates the database under `backend/data` unless `VANI_DATA_DIR` is set.

## Checks

Run the fast checks before opening a pull request:

```bash
cd backend && gofmt -w . && go vet ./... && go test ./...
cd app && npm run build
cd web && npm run build
```

`make check` runs `go vet` and the dashboard build. `make build` builds the
backend and dashboard, and `make site` builds the static site.

Integration tests use loopback SIP, RTP, and WebSocket servers:

```bash
cd backend
go test -tags=integration ./internal/media
```

The Piper test is skipped when the binary or voice models are not available. To
run it inside the Vani image, set `VANI_TEST_PIPER_BIN`,
`VANI_TEST_PIPER_DATA`, `VANI_TEST_PIPER_MAN`, and `VANI_TEST_PIPER_WOMAN`.

Build the SIP daemon through Docker, or natively on Ubuntu:

```bash
docker compose build sipd
# or
make -C sipd
```

## Code style

- Go code must be formatted with `gofmt` and pass `go vet`.
- Keep packages focused and prefer the standard library where it fits.
- Follow the existing React, TypeScript, and CSS patterns in `app/`.
- Add or update tests for behaviour changes, especially media and routing.
- Update `openapi.json` when the public `/v1` API changes.
- Update the README or `web/` docs when user-facing behaviour changes.

## Commits

Use small, focused commits with conventional prefixes:

```text
feat: add ...
fix: ...
docs: ...
test: ...
chore: ...
```

Avoid committing generated output such as `app/dist`, `web/dist`, `node_modules`,
or local runtime data. Keep unrelated changes in separate commits.

## Pull requests

A good pull request:

- Explains the problem and the approach.
- Stays focused on one logical change.
- Includes test results or reproduction steps.
- Includes screenshots for dashboard changes.
- Calls out migration, compatibility, or security implications.
- Does not include secrets, private data, or real recordings.

## Security

Do not test against a live Jio line with credentials from someone else. If a
change affects provisioning, credential storage, SIP exposure, or webhook
signatures, describe the impact clearly in the pull request. Report security
issues privately through GitHub's security advisory feature rather than a
public issue.

## License

By contributing, you agree that your contribution may be distributed under the
repository's MIT license, consistent with the existing project code. Vendored or
linked dependencies keep their own licenses; see `sipd/LICENSE` and
`sipd/third_party/`.
