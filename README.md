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
`COMPTE_BANGUAT_URL` (optional override of the Banguat web service endpoint, e.g. for a mirror or tests),
`COMPTE_ECB_URL` (same for the ECB feed).

## Exchange rates

Transfers between accounts of different currencies convert the amount with an exchange rate
(units of the destination currency per 1 of the source). Two ways to provide it:

- **Manual:** type the rate in the transfer form, or save one under *Cuentas y monedas → Tipos de cambio*.
- **Banco de Guatemala:** the official reference rate from the
  [TipoCambio web service](https://www.banguat.gob.gt/variables/ws/TipoCambio.asmx) (SOAP, `TipoCambioDia`).
  It only publishes **USD → GTQ**, so the button appears for that pair (either direction);
  every other pair is manual. If the service is down the API answers 502 and you can type the rate.
- **European Central Bank:** the daily
  [euro reference rates](https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml) (about 30 currencies against
  the EUR). *Actualizar desde el BCE* saves `EUR → X` for every currency you have (the EUR must be one of them;
  `source: ecb`) into the history; later transfers, charges and converted totals use them like any stored rate
  (the inverse and the USD pivot are derived). Preview with `GET /api/exchange-rates/ecb`, save with `POST`.

Rates are stored as integers (`rate × 10^8`) and conversions use integer math, rounding half up.
Every rate used (typed or from Banguat) is kept in a history; if the field is left empty, the newest stored
rate for the pair is used, or its inverse for the reverse direction. Editing one leg of a cross-currency
transfer changes only that leg's amount (the legs hold different currencies).

### Automatic daily refresh

Under *Propiedades → Tipos de cambio automáticos* each official source can be switched on (off by default;
`auto_rates_banguat`, `auto_rates_ecb` in `GET/PUT /api/settings`, which accepts partial updates). A background job
checks hourly and, for every enabled source that has not succeeded today, fetches the rates and saves them in the
history (`source` banguat/ecb). A failure is logged and retried at the next check. A rate with the same value and
date as the newest one for its pair is not stored again (both publish the last value over weekends). The day of the
last success is kept in `app_settings` (`last_auto_rates_<source>`). Both the Go and TS servers run the job.

### Spending by category

`GET /api/spending?from=&to=` groups expenses and payments in a date range by category, converted to the display
currency and sorted from the biggest: `{currency, total_minor, categories[{category_id, name, minor, by_currency[]}],
missing[]}`. Income and transfers are not spending; movements without a category come back with `category_id: null`.
Each (category, currency) is summed first and converted once; currencies with no rate path are left out and listed
in `missing`. The Panel's *Cuentas* tab draws it as bars for the month selected in the calendar (percentage of the
total), or as the original amounts per currency when the conversion checkbox is off.

### CSV export

*Cuentas y monedas → Exportar a CSV* downloads:

- `GET /api/export/transactions.csv?account_id=&from=&to=` (all optional): `date, account, currency, type, amount,
  description, category, budget, charged_currency, charged_amount, transfer_group`. Oldest first. `amount` is a
  decimal in the account's currency, **negative for expenses and payments**; when a movement was billed in another
  currency the original amount is in `charged_*` (same sign).
- `GET /api/export/accounts.csv`: `account, type, currency, balance, archived, display_currency,
  balance_in_display_currency` (empty when there is no rate path).

Files start with a UTF-8 BOM so Excel reads accents. Text cells beginning with `= + - @` are prefixed with `'`
so a spreadsheet never runs them as a formula.

### Totals in one currency

The Panel's *Cuentas* tab shows the total balance converted to the **display currency**, chosen under
*Propiedades* (`app_settings.display_currency`, default USD). Each account is converted with the newest
stored rate for its pair (or the inverse); if there is no direct pair, one intermediate currency is tried
(e.g. EUR → USD → GTQ; USD is the preferred pivot). Accounts whose currency has no rate path are left out of
the total and reported (`missing`) instead of guessed. The display currency can't be deleted while selected.
Converted figures are for display only: nothing is stored, and each hop rounds half up to the currency's decimals.

Budgets, scheduled payments, reminders and the calendar's day list are converted the same way: the API adds a
`display` object (`{currency, minor, via?}`; for budgets limit/spent/remaining) next to the original amount. It is
absent when the item is already in the display currency or no rate path exists. A checkbox on the Panel and on
Presupuestos (*Mostrar importes convertidos a XXX*, remembered in the browser) switches every list between the
converted amount (original in parentheses) and the **currency each item was created in**.

The forms for new accounts, budgets and scheduled payments preselect the display currency. Once another currency is
picked it is kept, and every saved account/budget/payment keeps the currency it was created with (changing the
display currency later does not touch existing ones).

### Monthly income and expenses

`GET /api/totals?from=&to=` sums income and expenses (payments count as expenses) in a date range, converted to the
display currency: `{currency, income_minor, expense_minor, net_minor, by_currency[], missing[]}`. Transfers between
accounts are not income or expense and are left out. Each currency is summed first and converted once (one rounding
per currency); currencies with no rate path are left out of the totals and listed in `missing`. `by_currency` holds
the same figures in each account currency. The Panel's *Cuentas* tab shows it for the month selected in the calendar:
converted when the checkbox is on, per original currency when off.

### Billing currency (what a payment is charged in)

Accounts and budgets already have their own currency. A **scheduled payment** or a **movement** can also be billed
in a different one (e.g. a USD subscription paid from a GTQ account):

- Scheduled payment: `currency_code` is the currency `amount_minor` is expressed in (empty = the account's).
  `POST /api/scheduled-payments/{id}/apply` accepts an optional `{rate, rate_source}`; without it the newest stored
  rate is used, and if there is none the API answers 400 `no exchange rate for X → Y; provide rate` (the UI asks).
- Movement: send `charged_currency` + `charged_minor` (and optionally `rate`/`rate_source`) instead of `amount_minor`.
- The account balance always moves in the **account's own currency**: the converted amount is stored in
  `amount_minor`, and the original is kept in `charged_currency`/`charged_minor` (shown as "cobrado …").
  A typed or Banguat rate is saved in the rate history, like in transfers.
- Editing a movement keeps the billed info only while the amount is unchanged; change the amount (or pick a billing
  currency again) and it is recomputed or dropped. A currency can't be deleted or re-scaled while anything is billed in it.

## UI

Dashboard layout: sidebar menu (Panel, Cuentas y monedas, Presupuestos, Categorías, Colores, Propiedades, Seguridad).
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
| GET/POST | `/api/transactions` | `?account_id=&from=&to=&limit=`; each row has `type` (payment/expense/income/transfer). POST may bill in another currency: `charged_currency`, `charged_minor`, optional `rate`/`rate_source` |
| PUT | `/api/transactions/{id}` | edit; transfer legs update as a pair (only amount/date/description) |
| DELETE | `/api/transactions/{id}` | transfer: both legs; applied payment: schedule rewinds to that due date |
| POST | `/api/transfers` | `{from_account_id, to_account_id, amount_minor}`; creates two linked legs. Different currencies: optional `rate` (+ `rate_source` `manual`/`banguat`), else the latest stored rate; answers `rate`, `to_amount_minor` |
| GET/POST | `/api/exchange-rates` | history, newest first; `POST {from, to, rate, rate_date?}` stores a manual rate |
| DELETE | `/api/exchange-rates/{id}` | |
| GET | `/api/exchange-rates/banguat` | today's official USD→GTQ rate, not saved (502 if the service fails) |
| POST | `/api/exchange-rates/banguat` | fetch today's official rate and save it (`source: banguat`) |
| GET | `/api/exchange-rates/ecb` | ECB `EUR → X` rates for your currencies, not saved (400 without EUR, 502 if the feed fails) |
| POST | `/api/exchange-rates/ecb` | fetch and save those rates (`source: ecb`) |
| GET/PUT | `/api/settings` | app properties; `{display_currency}` (must be an existing currency) |
| GET | `/api/summary` | active accounts converted to the display currency: `total_minor`, per-account `converted_minor` (null = no rate) and `via`, `missing` currencies |
| GET | `/api/export/transactions.csv` | `?account_id=&from=&to=`: movements as CSV download |
| GET | `/api/export/accounts.csv` | balances per account as CSV download |
| GET | `/api/spending` | `?from=&to=`: expenses by category converted to the display currency, biggest first, plus `missing` |
| GET | `/api/totals` | `?from=&to=`: income/expense/net converted to the display currency (transfers excluded), plus `by_currency` and `missing` |
| GET | `/api/calendar` | `?from=&to=` (max 70 days): done movements + scheduled occurrences (recurring projected; `done`/`scheduled`/`overdue`) |
| GET | `/api/colors` | color per movement type |
| PUT | `/api/colors/{kind}` | `{color: "#RRGGBB"}` |
| GET/POST | `/api/categories` | unique name (case-insensitive) |
| PUT | `/api/categories/{id}` | rename; 404 if missing, 400 if name taken |
| DELETE | `/api/categories/{id}` | 400 if still referenced |
| GET/POST | `/api/budgets` | GET returns spent/remaining/over per period, plus `display` (same figures in the display currency) |
| PUT | `/api/budgets/{id}` | full replace; currency locked while transactions are linked |
| DELETE | `/api/budgets/{id}` | unlinks its transactions, keeps them |
| GET/POST | `/api/scheduled-payments` | optional `currency_code` = billing currency (default: the account's); rows carry `account_currency` and `display` |
| PUT | `/api/scheduled-payments/{id}` | edit; `remind_days_before` 1–60 (0/omitted = 3) |
| DELETE | `/api/scheduled-payments/{id}` | hard delete if no payment history, otherwise deactivated |
| POST | `/api/scheduled-payments/{id}/apply` | pay the next occurrence, advance schedule; `{rate, rate_source}` optional (payments billed in another currency) |
| GET | `/api/reminders` | pending reminders |

## Roadmap

Done: budgets/categories CRUD, currency management, auth, edit/delete, UI forms, currency conversion
(manual or Banguat), converted dashboard totals with a configurable display currency.
Also done: converted budgets/upcoming payments with an original-currency toggle, and a billing currency for payments
and movements. Monthly income/expense totals are converted too, and the ECB is a second official rate source.
Rates can be refreshed automatically each day. CSV export of movements and balances is done. Spending by category is charted on the Panel. Ideas: more rate sources.
