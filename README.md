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

Env: `COMPTE_ADDR` (default `:8080`), `COMPTE_DB` (default `compte.db`),
`COMPTE_SECURE_COOKIE=1` (set when serving over HTTPS),
`COMPTE_BANGUAT_URL` (optional override of the Banguat web service endpoint, e.g. for a mirror or tests).

## Exchange rates

Transfers between accounts of different currencies convert the amount with an exchange rate
(units of the destination currency per 1 of the source). Two ways to provide it:

- **Manual:** type the rate in the transfer form, or save one under *Cuentas y monedas → Tipos de cambio*.
- **Banco de Guatemala:** the official reference rate from the
  [TipoCambio web service](https://www.banguat.gob.gt/variables/ws/TipoCambio.asmx) (SOAP, `TipoCambioDia`).
  It only publishes **USD → GTQ**, so the button appears for that pair (either direction);
  every other pair is manual. If the service is down the API answers 502 and you can type the rate.

Rates are stored as integers (`rate × 10^8`) and conversions use integer math, rounding half up.
Every rate used (typed or from Banguat) is kept in a history; if the field is left empty, the newest stored
rate for the pair is used, or its inverse for the reverse direction. Editing one leg of a cross-currency
transfer changes only that leg's amount (the legs hold different currencies).

## UI

Dashboard layout: sidebar menu (Panel, Cuentas y monedas, Presupuestos, Categorías, Colores, Seguridad).
The Panel has a month calendar on the left (dots per day, colored by movement type; filled = done,
hollow = scheduled, dashed = overdue; click a day to filter) and tabs on the right: Pagos, Cuentas, Programar.
Colors per type are editable under Colores. Plain ES modules, no build step (`web/static/`).

## Authentication

All `/api/*` routes except `/api/login` require a session. The UI redirects to `/login.html`.

- Sessions: random 256-bit token in an `HttpOnly`, `SameSite=Lax` cookie (`compte_session`, 14 days).
  Only the SHA-256 of the token is stored in SQLite, so a leaked DB can't be replayed.
- Passwords: bcrypt (cost 12). The initial user `alejandro@kreaker.dev` is seeded by
  `migrations/0001_init.sql` **as a hash**, never plaintext. Change the password after first login
  from the "Seguridad" section of the UI (10–72 chars; other sessions are revoked on change).
- Login is throttled (5 failures per email+IP per 15 min), uses one error message for unknown
  email and wrong password, and equalizes timing between both cases.
- Forgot the password? Reset it offline from the machine that holds the database:

  ```sh
  COMPTE_DB=./compte.db go run ./cmd/compte reset-password alejandro@kreaker.dev
  ```

  It prompts twice for the new password (no echo), applies the same policy as the UI
  (10–72 bytes, not equal to the email) and revokes **all** sessions of that user.
  Access to the database file is the authorization, so there is no HTTP endpoint for this.
  Run it with the server stopped, or restart it afterwards, to be safe.
- State-changing requests must be `application/json` and same-origin (CSRF guard).
- If you already have a `compte.db` created before auth was added, delete it (the seed lives in migration `0001`).
  Later schema changes ship as new migrations (e.g. `0002_calendar.sql`) and apply automatically.

## API

| Method | Path | |
|---|---|---|
| GET | `/healthz` | public |
| POST | `/api/login` | public; `{email, password}` sets the session cookie |
| POST | `/api/logout` | |
| GET | `/api/me` | current user |
| POST | `/api/password` | `{current_password, new_password}`; min 10 chars; revokes other sessions |
| GET/POST | `/api/currencies` | list with usage counts (`accounts`, `budgets`, `scheduled`, `transactions`); create `{code, name, minor_unit}` (code = 3 letters, 0–4 decimals) |
| PUT | `/api/currencies/{code}` | edit `{name, minor_unit}`; code is fixed; decimals locked (409) while accounts or budgets use it |
| DELETE | `/api/currencies/{code}` | 409 while any account or budget uses it |
| GET/POST | `/api/accounts` | balance = opening + income − expenses/payments; `?all=1` includes archived |
| PUT | `/api/accounts/{id}` | edit; `archived: true/false` archives/restores; currency locked once it has history |
| DELETE | `/api/accounts/{id}` | 409 if it has movements or scheduled payments (archive instead) |
| GET/POST | `/api/transactions` | `?account_id=&from=&to=&limit=`; each row has `type` (payment/expense/income/transfer) |
| PUT | `/api/transactions/{id}` | edit; transfer legs update as a pair (only amount/date/description) |
| DELETE | `/api/transactions/{id}` | transfer: both legs; applied payment: schedule rewinds to that due date |
| POST | `/api/transfers` | `{from_account_id, to_account_id, amount_minor}`; creates two linked legs. Different currencies: optional `rate` (+ `rate_source` `manual`/`banguat`), else the latest stored rate; answers `rate`, `to_amount_minor` |
| GET/POST | `/api/exchange-rates` | history, newest first; `POST {from, to, rate, rate_date?}` stores a manual rate |
| DELETE | `/api/exchange-rates/{id}` | |
| GET | `/api/exchange-rates/banguat` | today's official USD→GTQ rate, not saved (502 if the service fails) |
| POST | `/api/exchange-rates/banguat` | fetch today's official rate and save it (`source: banguat`) |
| GET | `/api/calendar` | `?from=&to=` (max 70 days): done movements + scheduled occurrences (recurring projected; `done`/`scheduled`/`overdue`) |
| GET | `/api/colors` | color per movement type |
| PUT | `/api/colors/{kind}` | `{color: "#RRGGBB"}` |
| GET/POST | `/api/categories` | unique name (case-insensitive) |
| PUT | `/api/categories/{id}` | rename; 404 if missing, 400 if name taken |
| DELETE | `/api/categories/{id}` | 400 if still referenced |
| GET/POST | `/api/budgets` | GET returns spent/remaining/over per period |
| PUT | `/api/budgets/{id}` | full replace; currency locked while transactions are linked |
| DELETE | `/api/budgets/{id}` | unlinks its transactions, keeps them |
| GET/POST | `/api/scheduled-payments` | |
| PUT | `/api/scheduled-payments/{id}` | edit; `remind_days_before` 1–60 (0/omitted = 3) |
| DELETE | `/api/scheduled-payments/{id}` | hard delete if no payment history, otherwise deactivated |
| POST | `/api/scheduled-payments/{id}/apply` | pay the next occurrence, advance schedule |
| GET | `/api/reminders` | pending reminders |

## Roadmap

Done: budgets/categories CRUD, currency management, auth, edit/delete, UI forms, currency conversion
(manual or Banguat). Ideas: dashboard totals converted to one currency, rates for more official sources.
