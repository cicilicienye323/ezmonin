# EZMonin

Send money home from Malaysia to Indonesia, from a phone browser.
A portfolio remittance app with a real double-entry ledger, Stripe for money in, and Xendit for money out. All money is fake.

![EZMonin in 17 seconds: the wallet balance, a BRI recipient whose name comes from the bank, and a paid transfer receipt](.github/preview.gif)

## The problem

Indonesian workers in Malaysia send part of their wage home in ringgit, and the family receives Rupiah in a BRI account, or only in a DANA or GoPay e-wallet. What matters to them is one number: how much arrives. A wrong digit in the account number sends a month's wage to a stranger.

EZMonin shows, before the PIN is asked, the locked rate, the RM5.00 fee, the total taken from the wallet, and the Rupiah the family receives. The sender types only the recipient's number; the bank's name comes back before saving, so a wrong digit is caught before any money moves.

## At a glance

| | |
|---|---|
| Money in | Stripe Checkout in MYR, card and FPX, test mode on a Malaysian sandbox account |
| Money out | Xendit Payouts v2 in test mode, to BRI, DANA and GoPay |
| Ledger | Double entry, 8 system accounts, every rule checked in Go and again in PostgreSQL |
| Rate | Daily MYR/IDR from Frankfurter, moved once a second by a fake FX partner over WebSocket |
| Screens | Sender app, mobile-first, Indonesian and English. Back office for Operators, with 2 charts |
| API | 26 routes, Go standard library `net/http`, 14 SQL migrations embedded in the binary |
| Tests | 120 Go tests against a real PostgreSQL, 47 web tests |
| Deploy | Docker Compose on a VPS: a 33.8 MB distroless API image, PostgreSQL, the fake partner, and nginx with HTTPS |

## How a transfer works

```mermaid
sequenceDiagram
    participant B as Sender's browser
    participant A as API
    participant L as Ledger (PostgreSQL)
    participant W as Payout worker
    participant X as Xendit
    B->>A: POST /api/quotes {amount}
    A-->>B: rate, fee, total, Rupiah, locked 30 s
    B->>A: POST /api/transfers {quote, recipient, PIN, key}
    A->>L: wallet → hold account, once per key
    A-->>B: transfer "held"
    loop every 5 s
        W->>L: reserve Rupiah from the stock
        W->>X: create payout, same idempotency key on every try
        W->>X: GET /v2/payouts/{id}
    end
    alt SUCCEEDED
        W->>L: close the hold, book the fee
    else FAILED or CANCELLED
        W->>L: hold back to the wallet, Rupiah back to the stock
    end
    B->>A: GET /api/transfers/{id}, every 2 s for 60 s
    A-->>B: receipt and the simulated SMS
```

1. **Quote.** The partner rate is the market rate less 0.25%. The customer rate is the partner rate less Rp40 per RM, rounded down. The quote is kept for 30 seconds.
2. **Send.** The PIN is checked, then the total moves from the wallet to a hold account in one ledger transaction. The browser's key makes a double tap or a retry after a lost reply record the money once.
3. **Pay out.** A worker inside the API reserves the Rupiah from EZMonin's stock and asks Xendit to pay. The status always comes from the Xendit API. A webhook only tells the worker to look now; its body is never trusted.
4. **Settle.** Success closes the hold. Failure puts the money back in the wallet. A payout Xendit reverses after success is undone in full.

### Pricing, with one example

| Item | Rule | Example |
|---|---|---|
| Partner rate | Market rate less 0.25%, rounded down | Rp3.540 per RM |
| Customer rate | Partner rate less Rp40 per RM, rounded down to whole Rupiah | Rp3.500 per RM |
| Fee | RM5.00 per transfer | RM5.00 |
| Total taken | Amount plus fee | RM500.00 + RM5.00 = RM505.00 |
| Family receives | Amount times customer rate, rounded down | Rp1.750.000 |
| EZMonin rate margin | Amount at the partner rate less what the family receives | Rp1.770.000 less Rp1.750.000 = Rp20.000 |

### Money rules

1. Every ledger transaction has at least 2 entries and sums to zero per currency. Changing currency goes through FX position accounts.
2. Amounts are integers in the smallest unit: MYR in sen, IDR in whole Rupiah. Rates are integers at scale 4 (35000000 is Rp3.500 per RM).
3. Every command carries a unique key, so it records money once.
4. Records are never changed. A correction is a reversing transaction that points at the original.
5. Uncertain money is held first, until the payout succeeds or fails.
6. The database refuses a balance below zero on any account that may not go negative, whatever the code does.

Rules 1, 4 and 6 are enforced twice: in `internal/ledger`, and again by triggers and CHECK constraints in migration 003.

## Design decisions

| Decision | Chosen | Alternative | Why |
|---|---|---|---|
| Balances | Double-entry ledger, balance = sum of entries | A balance column per wallet | A column can drift and cannot explain itself. Entries that sum to zero can be audited line by line |
| Ledger guard | Rules in Go and again in the database; the API connects as a role that may only `SELECT` and `INSERT` ledger rows | Trust the Go code | A bug or a hand-typed query cannot break the books. `TestAPIRoleCannotGoAroundTheLedger` proves it |
| Amounts | Integers in sen and Rupiah, rates at scale 4 | `float64` or decimal strings | No rounding drift; every rounding step is written down and rounds down |
| Payout status | Ask the Xendit API, webhook only as a nudge | Trust the webhook body | A forged or replayed webhook cannot mark money as paid |
| Double submit | One key per intent, from the browser | Block by time window | A retry after a timeout is safe and returns the first result |
| Recipient check | Type the number, the bank's name is shown, then save | Type the name and compare it | Users expect the bank-app flow. Showing names makes guessing numbers worth more, so every check counts (10 per hour) and saving needs a check of the same number |
| Gateways in tests | Small fake Stripe and fake Xendit servers in `cmd/` | Mocks inside the tests | The real HTTP code, signatures and retries run in every test; the real sandboxes were then tried once |
| Dependencies | Standard library first: no web framework, no router, charts in hand-written SVG | Gin, React Router, a chart library | 3 direct Go modules (pgx, Stripe, WebSocket); less to audit and to update |

## Security

- **PIN:** 6 digits, PBKDF2-SHA256 with 600,000 iterations and a random salt. Too-easy PINs such as `123456` are refused. 5 wrong PINs lock the account for 15 minutes, then 1 hour, then 24 hours.
- **Sessions:** a random token in an `HttpOnly`, `SameSite=Lax` cookie, `Secure` over HTTPS. Only its SHA-256 is stored. A sender session ends after 7 days without a request.
- **Forms from other sites:** every POST must be JSON, so a plain HTML form on another site cannot post.
- **Rate limits:** 20 sign-in attempts per 15 minutes and 10 sign-ups per hour per network, counted from the client IP that the trusted proxy appends, never from a header the client controls (`TestClientIPCannotBeForged`).
- **Webhooks:** Stripe events need a valid signature made in the last 5 minutes. Xendit callbacks need the verification token, compared in constant time.
- **Access:** every query of a sender's data is filtered by the signed-in sender; no row is read by an id alone.
- **Keys:** the API refuses to start with a Stripe key that is not `sk_test_` or `rk_test_`, or a Xendit key that is not `xnd_development_`. Keys live in a server file readable only by its owner, never in the repository.

## Known limits

- Fake money only. No real payment or payout is ever made.
- The recipient name check is simulated. Xendit test mode does not offer one, so the API looks numbers up in a fixed directory of 6 test accounts in `internal/recipient`. No bank is asked.
- The SMS to the recipient is simulated. Its text is stored and shown on the sender's screen; nothing is sent.
- In Xendit test mode a payout to BRI succeeded in about 5 seconds, and one to GoPay took about 5.5 minutes. The receipt reads the status for 60 seconds; after that, reopen it.
- The check limit is per account, so many accounts multiply it.
- One API process. The sign-in and sign-up limits are counted in memory, so they reset on restart and are not shared between processes.
- No KYC, no remittance licence, no native app, and no currency other than MYR and IDR.

## Code map

| Where | What it does |
|---|---|
| `cmd/ezmonin` | The API: accounts, wallet, top-up, recipients, quotes and transfers, payout worker, Rupiah stock worker, back office, and the `create-operator` command |
| `internal/ledger` | The double-entry ledger: `Post`, `Reverse`, wallet and balance reads |
| `internal/db/migrations` | SQL migrations 001 to 014 |
| `internal/account` | Input rules for names, phones, PINs and emails, and PBKDF2 hashing |
| `internal/recipient` | Input rules for recipients and the simulated bank directory |
| `cmd/mitra`, `internal/mitra`, `internal/feed` | The fake FX partner and the messages of its feed |
| `cmd/fakestripe`, `cmd/fakexendit` | Fake gateways for local runs and tests |
| `web/src` | Sender screens, back office, and every word in both languages in `i18n.ts` |
| `deploy/` | Dockerfile, Compose file, nginx sites, and the install and key scripts for the VPS |

## Run locally

You need Go 1.26.5, Node with npm, and Docker. Run every command from the repo root.

1. Copy the settings file: `cp .env.example .env`
2. Install the web packages: `npm install --prefix web`
3. To try top-ups and payouts without real keys, set these values in `.env`. They are the public values of the local fakes, not secrets, and the API accepts them only when the matching API base is `127.0.0.1` or `localhost`.

   ```
   STRIPE_SECRET_KEY=sk_test_fake
   STRIPE_WEBHOOK_SECRET=whsec_fake_local
   STRIPE_API_BASE=http://127.0.0.1:8092
   XENDIT_SECRET_KEY=xnd_development_fake
   XENDIT_CALLBACK_TOKEN=fake_local_token
   XENDIT_API_BASE=http://127.0.0.1:8093
   ```

4. Start PostgreSQL: `docker compose up -d`
5. Start each program in its own terminal:

   | Terminal | Command | Port |
   |---|---|---|
   | 1 | `go run ./cmd/mitra` (fake FX partner) | 8090 |
   | 2 | `go run ./cmd/fakestripe` | 8092 |
   | 3 | `go run ./cmd/fakexendit` | 8093 |
   | 4 | `go run ./cmd/ezmonin` (API, runs the migrations at start) | 8091 |
   | 5 | `npm run dev --prefix web` | 5181 |

6. Open http://127.0.0.1:5181/status. It should say "API: ok". The sender app is http://127.0.0.1:5181 and the back office http://127.0.0.1:5181/backoffice.

Only terminals 1, 4 and 5 are required. Without the Stripe settings, top-up is off. Without the Xendit settings, payouts are off and transfers stay held.

Test recipients in the simulated bank directory:

| Send to | Number | Name shown |
|---|---|---|
| BRI | `002301000123308` | AMINAH |
| BRI | `034101000743303` | SRI WAHYUNINGSIH BINTI SLAMET RIYADI |
| DANA | `081234567890` | AMINAH |
| GoPay | `085711223344` | BUDI SANTOSO |
| BRI | `002301000777777` | DEWI LESTARI, whose payout fails on the fake Xendit |
| BRI | `002301000999999` | none: "The bank cannot be checked right now" |

Any other number answers "Account not found".

### Operator account

There is no sign-up for Operators. Create one while PostgreSQL runs:

```
go run ./cmd/ezmonin create-operator -email ops@example.test -name "Nurul Operator"
```

The command prints a random 16-character password once and stores only its hash.

### Reset the local database

`docker compose down -v`, then `docker compose up -d`. This deletes every account and ledger record; the database itself refuses `DELETE` and `TRUNCATE` on the ledger tables.

## Tests

```
go vet ./... ; go test -p 2 ./... ; npm test --prefix web
```

- PostgreSQL in Docker must run. Each API test creates its own schema `test_<random>` and drops it at the end.
- The API tests connect as the same restricted role the API uses, so a missing grant fails a test.
- Type check and production build of the web app: `npm run build --prefix web`.

Tests worth reading: `TestSameCommandTwiceRecordsOnce`, `TestAllEntriesSumToZero`, `TestConcurrentWithdrawalsNeverGoBelowZero` and `TestAPIRoleCannotGoAroundTheLedger` in `internal/ledger`, and `TestClientIPCannotBeForged` and `TestSaveNeedsACheckOfThatNumber` in `cmd/ezmonin`.

## Documents

| Document | Content |
|---|---|
| [Business requirements](docs/brd.md) | Background, goals, scope, stakeholders, business rules with numbers |
| [Use cases](docs/use-cases.md) | One use case per actor goal, with main and alternative flows |
| [Flows](docs/flows.md) | Sequence diagrams for top-up, send, payout and the rate feed, and the transfer states |
| [Data model](docs/erd.md) | Entity relationship diagram, tables and constraints, ledger accounts, database role |
| [User acceptance tests](docs/uat.md) | Scenarios a reviewer can run locally with the fakes |
