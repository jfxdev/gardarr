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

To check your files against these rules before pushing, run them type-aware with a throwaway config. The temporary tsconfig includes tests, which `tsconfig.app.json` excludes:

```bash
cd frontend
echo '{ "extends": "./tsconfig.app.json", "include": ["src"], "exclude": [] }' > tsconfig.check.json
cat > eslint.check.config.js <<'EOF'
import tseslint from 'typescript-eslint'
export default tseslint.config({
  files: ['**/*.{ts,tsx}'],
  extends: [tseslint.configs.base],
  languageOptions: { parserOptions: { project: './tsconfig.check.json', tsconfigRootDir: import.meta.dirname } },
  rules: {
    '@typescript-eslint/no-confusing-void-expression': 'error',
    '@typescript-eslint/no-floating-promises': 'error',
    '@typescript-eslint/no-misused-promises': 'error',
    '@typescript-eslint/unbound-method': 'error',
  },
})
EOF
npx eslint -c eslint.check.config.js <files you changed>; rm eslint.check.config.js tsconfig.check.json
```

Older files (for example `Profile.tsx` and `Settings.tsx`) still have pre-existing findings. Codacy only reports lines a PR adds or changes, so fix the lines you touch rather than reformatting whole files.

### Backend (Go)

- **Cookies in tests must set `HttpOnly: true, Secure: true`**, including cookies served by fake qBittorrent servers. Codacy flags any `http.Cookie` without them, even in `_test.go`. Follow `internal/routes/api/v1/workers/overview_test.go`.
- **Do not import `crypto/sha1`.** BitTorrent v1 info-hashes are SHA-1 by protocol. Use `pkg/torrentfile` (`InfoHash`, `InfoHashes`), which carries the justification comment. Tests included.
- Run `gofmt` and `go vet ./...` before committing.

## Database: foreign keys are enforced in production

Production SQLite runs with `PRAGMA foreign_keys=ON` (`internal/infra/database/database.go`), and Postgres always enforces foreign keys. `database.SetupTestDB` and `SetupTestDBWithCache` do **not** enforce them, so tests built on them miss ordering bugs.

- Delete dependent rows **before** the row they reference, in one transaction. Deleting a user first used to fail with `FOREIGN KEY constraint failed` for anyone with a session or API token.
- When you add a table that references `users`, add it to `userDependents` in `internal/repository/user/repository.go`. A GORM relation such as ``User User `gorm:"foreignKey:UserUUID;references:UUID"` `` creates a real foreign key.
- Test anything that deletes or cascades with `database.SetupTestDBWithForeignKeys(t)`. It uses one connection, enforces foreign keys and runs all migrations, like production. Make the test fail against the broken order before trusting it.

## API tokens and the MCP server

- Bearer tokens pass through `SessionMiddleware`, but only reach routes in the **deny-by-default allowlist** (`internal/middlewares/token_policy.go`). A new route module is closed to tokens until listed there. Only list operational routes. Never list users, settings, signup, profile, integrations or token management.
- MCP tools (`internal/mcpserver`) call services directly, never HTTP. Register each one with `addTool` at the right level (`accessRead`, `accessWrite` or `accessAdmin`). Validate input with `validate(...)` against the same `schemas` structs the REST handlers bind; MCP bypasses gin binding.
- Tests that validate schemas using custom tags (for example `instancetype` on `WorkerCreateSchema`) must register them first, as `internal/mcpserver/fixture_test.go` does in `TestMain`. Otherwise the validator panics with `Undefined validation function`.
- gin's `binding:"required"` rejects zero values. An `int` field tagged `required,min=-1` rejects `0`. Check numeric limits explicitly instead of reusing such tags.

## Tests and coverage

- New features should keep coverage of their new code at **80% or more**; Codacy also tracks it.
  - Go: `go test -coverprofile=cover.out -coverpkg=<pkgs> <pkgs>`.
  - Frontend: `npx vitest run --coverage --coverage.include='<paths>'`.
- Exercise MCP tools end to end with the fixture in `internal/mcpserver/fixture_test.go`: real services, migrated SQLite and a fake qBittorrent Web API.
- Go tests are table-driven where it fits. Frontend tests live in `__tests__` next to the code and mock `react-i18next` with a stable `t` function (see `src/__tests__/Tags.test.tsx`).
