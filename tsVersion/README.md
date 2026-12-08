# Compte — TypeScript version (learning)

Same app as the Go version, written in TypeScript to learn the language by comparison.
It shares `../migrations/` (same SQLite schema) and `../web/static/` (same UI).

## Run

```sh
npm install
npm run dev        # http://localhost:8081, auto-reload
npm test           # node:test via tsx
npm run typecheck  # tsc --noEmit
```

Env: `COMPTE_PORT` (default 8081), `COMPTE_DB` (default `compte-ts.db`).

## Go → TypeScript cheat sheet

| Go | TypeScript here |
|---|---|
| `internal/store` structs | `interface` in `src/store.ts` |
| `*int64` (nullable) | `number \| null` |
| `errors.Is(err, ErrInvalid)` | `err instanceof InvalidError` |
| `(string, bool)` returns | tuple `[string, boolean]` |
| `net/http` ServeMux | Hono routes in `src/server.ts` |
| `modernc.org/sqlite` | built-in `node:sqlite` (`DatabaseSync`) |
| `go test` | `node:test` + `tsx --test` |
| `defer tx.Rollback()` | `try { ... } catch { ROLLBACK; throw }` |
| goroutine + ticker | `setInterval` |

## Reading order

1. `src/money.ts` — pure functions, types basics
2. `src/db.ts` — modules, `Set`, type assertions (`as`)
3. `src/store.ts` — interfaces, unions, classes, custom errors
4. `src/server.ts` — async/await, middleware, error handler
5. `src/index.ts` — wiring, signals
6. `src/store.test.ts` — tests

Money is integer minor units (cents) everywhere, never floats.
