# AGENTS.md

Rules for AI coding agents working on Gardarr. Read `CLAUDE.md` for architecture and commands. This file lists the mistakes that were made and caught in review (Codacy, failing tests in production-like setups). Each rule says what to do and why.

## Quality gate: Codacy

Every PR is analysed by Codacy, and new issues block the merge. The project `npm run lint` does **not** enable the type-aware rules Codacy reports, so a clean local lint does not mean a clean PR. Follow these patterns in every file you add or change, tests included.

### Frontend (TypeScript/React)

- **No void expression in arrow shorthand** (`@typescript-eslint/no-confusing-void-expression`). Use braces whenever the body returns nothing:
  ```tsx
  onClick={() => { setOpen(false); }}          // not: onClick={() => setOpen(false)}
  await waitFor(() => { expect(fn).toHaveBeenCalled(); });   // not: waitFor(() => expect(...))
  ```
- **No floating promises** (`no-floating-promises`). Mark intentional fire-and-forget calls with `void`:
  ```tsx
  useEffect(() => { void loadTokens(); }, [loadTokens]);
  ```
- **No async functions as event handlers** (`no-misused-promises`). Wrap them:
  ```tsx
  onClick={() => { void handleSubmit(); }}     // not: onClick={handleSubmit}
  ```
- **No unbound methods in tests** (`unbound-method`). Do not assert on class methods such as `api.get` or `apiTokenService.listTokens`. Mock with standalone functions from `vi.hoisted` and assert on those:
  ```ts
  const serviceMock = vi.hoisted(() => ({ listTokens: vi.fn() }));
  vi.mock("@/services/apiTokens", () => ({ apiTokenService: serviceMock }));
  vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [] });
  expect(serviceMock.listTokens).toHaveBeenCalled();
  ```

Before pushing frontend changes, run:

```bash
cd frontend
npm run lint:strict                    # changed lines vs origin/main, like Codacy (set LINT_BASE for another base)
npm run lint:strict -- <files...>      # every line of specific files
npm run lint:strict -- --fix <files>   # apply automatic fixes (explicit files or --all only)
```

It runs these rules with type information on `src/` (tests included) and `vite.config.ts` (`eslint.strict.config.js`, `tsconfig.lint-strict.json`, `scripts/lint-strict.mjs`).

Older files (for example `Profile.tsx` and `Settings.tsx`) still have pre-existing findings. Codacy only reports lines a PR adds or changes, and so does the default `lint:strict` run, so fix the lines you touch rather than reformatting whole files.

### Node scripts (`frontend/scripts`, config files)

Codacy also applies `eslint-plugin-security` and `eslint-plugin-security-node` to plain JavaScript:

- Avoid regular expressions with nested or optional groups (`detect-unsafe-regex`). Parse simple formats with `split`.
- Do not call `fs` functions with computed paths (`detect-non-literal-fs-filename`). Prefer data that already guarantees the file exists, such as `git diff --diff-filter=ACMR`.
- Wrap the body of every `async` function in `try/catch` (`detect-unhandled-async-errors`), and call it with `void main()`.
- Print dynamic text with `process.stdout.write`, not `console.log(variable)` (`detect-crlf`).

### Backend (Go)

- **Cookies in tests must set `HttpOnly: true, Secure: true`**, including cookies served by fake qBittorrent servers. Codacy flags any `http.Cookie` without them, even in `_test.go`. Follow `internal/routes/api/v1/workers/overview_test.go`.
- **Do not import `crypto/sha1`.** BitTorrent v1 info-hashes are SHA-1 by protocol. Use `pkg/torrentfile` (`InfoHash`, `InfoHashes`), which carries the justification comment. Tests included.
- Run `gofmt` and `go vet ./...` before committing.
- CI also runs `golangci-lint` v1.62.2 (for example `ineffassign`), and `go vet` does not catch those. Run it with the CI Go version, because a newer local toolchain makes v1.62.2 fail with export-data errors:
  ```bash
  cd backend
  GOTOOLCHAIN=go1.25.3 go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.62.2
  GOTOOLCHAIN=go1.25.3 golangci-lint run
  ```
  Use the `GO_VERSION` from `.github/workflows/build.yml`.

## Database: foreign keys are enforced in production

Production SQLite runs with `PRAGMA foreign_keys=ON` (`internal/infra/database/database.go`), and Postgres always enforces foreign keys. `database.SetupTestDB` and `SetupTestDBWithCache` do **not** enforce them, so tests built on them miss ordering bugs.

- Delete dependent rows **before** the row they reference, in one transaction. Deleting a user first used to fail with `FOREIGN KEY constraint failed` for anyone with a session or API token.
- When you add a table that references `users`, add it to `userDependents` in `internal/repository/user/repository.go`. A GORM relation such as ``User User `gorm:"foreignKey:UserUUID;references:UUID"` `` creates a real foreign key.
- Test anything that deletes or cascades with `database.SetupTestDBWithForeignKeys(t)`. It uses one connection, enforces foreign keys and runs all migrations, like production. Make the test fail against the broken order before trusting it.

- **Store timestamps you compare in SQL in UTC** (`t.UTC()`), and compare against UTC too. SQLite keeps times as text, so a stored `-03:00` offset compares wrongly against other offsets. API token expiries had this bug.
- **Update only the fields a caller sent** (see `PatchTag`, `PatchCategory`). Reading a row, changing it and writing every column back silently reverts concurrent edits to other fields.
- **Count-then-insert limits must be atomic**: run them in one transaction that locks the owning row on Postgres (see `CreateTokenWithinLimit`).

## API tokens and the MCP server

- Bearer tokens pass through `SessionMiddleware`, but only reach routes in the **deny-by-default allowlist** (`internal/middlewares/token_policy.go`). A new route module is closed to tokens until listed there. Only list operational routes. Never list users, settings, signup, profile, integrations or token management.
- MCP tools (`internal/mcpserver`) call services directly, never HTTP. Register each one with `addTool` at the right level (`accessRead`, `accessWrite` or `accessAdmin`). Validate input with `validate(...)` against the same `schemas` structs the REST handlers bind; MCP bypasses gin binding.
- Tests that validate schemas using custom tags (for example `instancetype` on `WorkerCreateSchema`) must register them first, as `internal/mcpserver/fixture_test.go` does in `TestMain`. Otherwise the validator panics with `Undefined validation function`.
- Validate **every** input of a tool or handler before the first side effect, so an invalid field never leaves a resource half updated.
- Tell storage failures apart from bad credentials: only unknown, expired or revoked tokens count towards the auth rate limiter (`apitoken.IsCredentialError`); anything else is a 500.
- The MCP transport caps request bodies (`maxRequestBodyBytes` in `internal/mcpserver/server.go`). Keep it above any payload a tool accepts, including base64 overhead.
- Return `pkg/errors` sentinels (`ErrInvalidUUID`, `ErrWorkerNotFound`, …) for client mistakes so handlers answer 400/404, not 500.
- gin's `binding:"required"` rejects zero values. An `int` field tagged `required,min=-1` rejects `0`. Check numeric limits explicitly instead of reusing such tags.

## Tests and coverage

- New features should keep coverage of their new code at **80% or more**; Codacy also tracks it.
  - Go: `go test -coverprofile=cover.out -coverpkg=<pkgs> <pkgs>`.
  - Frontend: `npx vitest run --coverage --coverage.include='<paths>'`.
- Exercise MCP tools end to end with the fixture in `internal/mcpserver/fixture_test.go`: real services, migrated SQLite and a fake qBittorrent Web API.
- Go tests are table-driven where it fits. Frontend tests live in `__tests__` next to the code and mock `react-i18next` with a stable `t` function (see `src/__tests__/Tags.test.tsx`).
