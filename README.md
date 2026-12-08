# compte

An app for tracking expenses, payments, accounts, and currencies for personal and family budgets.

Design and brand spec: [`docs/Design.md`](docs/Design.md). Logos and banners: [`assets/brand/`](assets/brand/).

## Stack

- Go 1.25+, stdlib `net/http` (Go 1.22+ route patterns)
- SQLite via `modernc.org/sqlite` (pure Go, no CGO), single-file DB
- Static UI embedded in the binary (`web/static`)
- Money stored as integer minor units (cents), never floats

## Layout

```
cmd/compte/         entrypoint (config, wiring, graceful shutdown)
internal/config/    env config
internal/db/        open SQLite + run embedded migrations
internal/store/     all SQL: accounts, transactions, budgets, scheduled payments, reminders
internal/server/    HTTP routes (JSON API + static UI)
internal/scheduler/ hourly reminder generation
internal/money/     parse/format minor units
migrations/         *.sql schema (embedded)
web/static/         index.html, css, js, logo
assets/brand/       SVG logos, icons, banners
tsVersion/          TypeScript port, for learning
```

## Run

```sh
make run     # http://localhost:8080
make test
make build   # bin/compte, single static binary
```

Env: `COMPTE_ADDR` (default `:8080`), `COMPTE_DB` (default `compte.db`).

## API

| Method | Path | |
|---|---|---|
| GET | `/healthz` | |
| GET/POST | `/api/accounts` | balance = opening + income − expenses/payments |
| GET/POST | `/api/transactions` | `?account_id=&limit=` |
| GET | `/api/budgets` | spent vs limit per budget period |
| GET/POST | `/api/scheduled-payments` | |
| POST | `/api/scheduled-payments/{id}/apply` | pay the next occurrence, advance schedule |
| GET | `/api/reminders` | pending reminders |

## Roadmap

Budgets/categories CRUD endpoints, currency conversion, auth, edit/delete, UI forms.
