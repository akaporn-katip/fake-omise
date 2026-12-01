# fake-omise

A stand-in for the [Omise](https://docs.omise.co) payment API for local development and tests.
It speaks enough of the real API — same payloads, same identifiers, same error envelope — that the
official SDKs work against it, and it models the one thing Omise's sandbox makes awkward to test:
**a card that authenticates with 3-D Secure once, then gets charged again and again without a
challenge.**

Go, one binary, SQLite. No account, no dashboard, no network.

## Why

Omise disables Charge Schedules for 3-D Secure-enabled accounts and has no concept of a card that is
"already authenticated", so there is no way to walk the real card-on-file story end to end:

```
3DS + 0 THB validation charge  →  card authenticated  →  merchant-initiated charges, no 3DS
```

This fake implements that story, keeps the Omise wire format, and lets you decide *when* a challenge
happens so failure paths are testable.

## Quick start

```bash
go run ./cmd/fake-omise -addr :8080 -db ./fake-omise.db

# tokenize (any test key works)
TOKEN=$(curl -s -u skey_test_4xs8breq3htbkj03d2x: http://localhost:8080/tokens \
  -d 'card[number]=4242424242424242' \
  -d 'card[expiration_month]=12' \
  -d 'card[expiration_year]=2030' \
  -d 'card[security_code]=123' | jq -r .id)

# store the card on a customer
CUSTOMER=$(curl -s -u skey_test_4xs8breq3htbkj03d2x: http://localhost:8080/customers \
  -d "card=$TOKEN" -d 'email=somchai@example.com' | jq -r .id)

# 0 THB validation charge — returns pending + authorize_uri
curl -s -u skey_test_4xs8breq3htbkj03d2x: http://localhost:8080/charges \
  -d amount=0 -d currency=THB -d "customer=$CUSTOMER" \
  -d 'return_uri=https://merchant.example/orders/1/complete'

# later charges just work — no 3DS, no return_uri
curl -s -u skey_test_4xs8breq3htbkj03d2x: http://localhost:8080/charges \
  -d amount=4900 -d currency=THB -d "customer=$CUSTOMER"
```

Open the `authorize_uri` in a browser to play the cardholder, or finish it headlessly:

```bash
curl -s -u skey_test_4xs8breq3htbkj03d2x: -X POST \
  http://localhost:8080/_fake/charges/$CHARGE/authorize -d outcome=success
```

### Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `:8080` | listen address |
| `-db` | `fake-omise.db` | SQLite file (`:memory:` works) |
| `-3ds` | `always` | `always`, `zero_amount` or `off` — when a challenge is required |
| `-3ds-acs` | `manual` | `manual` (a person clicks the page) or `auto` (a `GET` of `authorize_uri` completes the challenge) |
| `-webhook` | none | URL that receives event webhooks |
| `-base-url` | request host | origin used to build `authorize_uri` |

## Docker

```bash
docker build -t fake-omise .
docker run --rm -p 8080:8080 -v fake-omise-data:/data fake-omise

# any flag can be passed through
docker run --rm -p 8080:8080 fake-omise -3ds zero_amount -webhook http://host.docker.internal:9000/hook
```

The image is distroless, runs as non-root, and keeps its SQLite database in `/data` (mount a volume to
survive restarts). CI builds and smoke-tests the image on every push; tagged releases publish
multi-arch images to GHCR:

```bash
docker run --rm -p 8080:8080 ghcr.io/akaporn-katip/fake-omise:v0.1.0
```

## Embedded in Go tests

The `fakeomise` package is importable from any module, so a merchant's own test suite can run its
gateway adapter against the fake in-process:

```go
import "github.com/akaporn-katip/fake-omise/fakeomise"

srv := fakeomise.NewTestServer(t, fakeomise.Options{}) // fresh SQLite per test, closed automatically

// point your client at srv.URL
```

`Options` mirrors the flags: `ThreeDS`, `ACS`, `WebhookURL`, `BaseURL`, `DBPath`, `Logger`.

## Endpoints

| Method | Path | Notes |
| --- | --- | --- |
| POST | `/tokens` | single-use card tokens |
| GET/POST | `/customers`, `/customers/{id}` | create, list, retrieve, update (incl. `default_card`) |
| DELETE | `/customers/{id}` | soft delete |
| GET/POST | `/customers/{id}/cards` | list, add from token |
| GET/DELETE | `/customers/{id}/cards/{card}` | retrieve, delete (promotes a new default) |
| POST/GET | `/charges`, `/charges/{id}` | create, list, retrieve; `ref_id` or `Idempotency-Key` makes a retry safe |
| POST | `/charges/{id}/capture` | capture an authorized charge, optionally partially |
| GET/POST | `/payments/{id}/authorize` | the Authorization Page (no API key needed); `GET` completes the challenge under `-3ds-acs auto` |
| GET | `/events`, `/events/{id}` | event log with webhook deliveries |
| POST | `/_fake/charges/{id}/authorize` | headless 3DS completion |
| POST | `/_fake/reset` | wipe every object |

Authentication is Omise-style Basic auth: any `skey_test_*` or `pkey_test_*` works, live keys are
rejected.

### Idempotency

Omise's documented mechanism is the **`ref_id` parameter** on `POST /charges`: "Your idempotency
reference ID, sent as `ref_id` when you create the charge to prevent a retried request from creating a
second charge" ([charges API](https://docs.omise.co/charges-api)). The fake implements it — a second
charge with a `ref_id` that has already created one returns that charge instead of creating another,
and `ref_id` is echoed on the charge object when it was sent:

```bash
curl -s -u skey_test_x: http://localhost:8080/charges -d ref_id=invoice_4821 \
  -d amount=4900 -d currency=THB -d "customer=$CUSTOMER"   # charges once, however many times you run it
```

`POST /charges` and `POST /customers` **also** honour an `Idempotency-Key` header the same way. Omise
documents no such header, so this is a fake-omise extension, not fidelity: **a biller that relies on
the header here is unprotected against the real Omise.** Use `ref_id` for a charge you must not
double-take.

A key is remembered per endpoint, so the same string on `/charges` and `/customers` is two keys, and a
replay is answered before a `tokn_` in the request is spent. The replay returns the object's *current*
state rather than a recording of the first response, and a reused key carrying a different body is not
rejected. `POST /_fake/reset` forgets every key.

## How the 3DS flow behaves

1. `POST /charges` for a card whose fingerprint has not been authenticated →
   `status: "pending"`, `authorize_uri`, `expires_at` (one hour).
2. The cardholder opens `authorize_uri`, enters any OTP, and chooses **Authenticate** or **Decline**.
3. The fake marks the charge and redirects to `return_uri`. A charge that *succeeded* also records
   its card's fingerprint as authenticated; one that failed — the cardholder declined, the card
   fails validation, or the issuer declined it — does not, so the retry is challenged again.
4. `GET /charges/{id}` returns the truth — the redirect itself never decides anything.

A challenge is *not* issued when the card's fingerprint is already authenticated, which is what makes
merchant-initiated charges silent.

### Letting the page finish by itself

Omise's test account auto-posts its ACS page, so a browser sent to `authorize_uri` returns to
`return_uri` with nobody clicking. Start the fake with `-3ds-acs auto` to behave the same way: the
first `GET` of a pending charge's `authorize_uri` completes the challenge and answers `303` to
`return_uri`. This is what a Playwright or Cypress suite wants; `manual` remains the default so the
clickable page — and the **Decline** button — stay.

`auto` does not force success: a card that fails validation still fails, and the browser is still
sent back to `return_uri`. To make the *cardholder* decline in either mode, use
`POST /_fake/charges/{id}/authorize` with `outcome=fail`.

### Forcing an outcome

```bash
curl ... -H 'X-Fake-3DS: off'          # skip 3DS for this request
curl ... -H 'X-Fake-3DS: challenge'    # require it, even for a known card
curl ... -H 'X-Fake-3DS: frictionless' # succeed without a challenge and mark the card authenticated
```

### Test cards

The documented Omise test numbers behave the same way here (`https://docs.omise.co/api-testing`):

| Card | Result |
| --- | --- |
| `4242 4242 4242 4242`, `4111 1111 1111 1111`, `5555 5555 5555 4444`, … | successful charge, 3DS challenge |
| `4111 1111 1114 0011` | 3DS challenge, then `insufficient_fund` |
| `4111 1111 1113 0012` | 3DS challenge, then `stolen_or_lost_card` |
| `4111 1111 1112 0013` | 3DS challenge, then `failed_processing` |
| `4111 1111 1111 0014` | 3DS challenge, then `payment_rejected` |
| `4111 1111 1119 0016` | 3DS challenge, then `failed_fraud_check` |
| `4111 1111 1118 0017` | 3DS challenge, then `invalid_account_number` |
| `4111 1111 1115 0002` | 3DS *enrollment* failure — the charge fails at creation |
| `4111 1111 1114 0003` | 3DS *validation* failure — the challenge always fails |

Any other 12–19 digit number is treated as a successful card. A missing `return_uri` on a charge that
needs 3DS fails with `payment_rejected`, as Omise does.

The decline cards are *enrolled* in 3DS, so like Omise they are challenged first and fail when the
challenge completes — the failure shows up on `charge.complete`, not on `charge.create`. Send
`X-Fake-3DS: off` (or run with `-3ds off`) to see them fail at creation instead. A declined charge
does not put its card on file, so the retry is challenged again
([ADR-0005](./docs/adr/0005-a-decline-happens-after-the-challenge.md)).

## Using the real SDKs

`omise-go` hard-codes its endpoints, so rewrite the host in a transport:

```go
client, _ := omise.NewClient("pkey_test_x", "skey_test_x")
client.Transport = fakeTransport{base: "http://localhost:8080"}
```

```go
type fakeTransport struct{ base string }

func (t fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "api.omise.co" || r.URL.Host == "vault.omise.co" {
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(t.base, "http://")
	}
	return http.DefaultTransport.RoundTrip(r)
}
```

When you proxy this way the request keeps `Host: api.omise.co`, so start the server with
`-base-url http://localhost:8080` to keep `authorize_uri` pointing at the fake. This exact setup is
verified against `github.com/omise/omise-go` v1.7.2.

## Webhooks

Events are always persisted and readable at `GET /events`. When `-webhook` is set, each event is
POSTed as JSON with up to three attempts (200 ms, then 600 ms backoff) and every attempt is recorded
in the event's `webhook_deliveries`. There is no signature header — verify nothing.

Emitted keys: `charge.create`, `charge.complete`, `charge.capture`, `customer.create`,
`customer.update`, `customer.destroy`, `card.create`, `card.destroy`, `token.create`.

## Deliberate deviations from Omise

| Behaviour | Omise | fake-omise |
| --- | --- | --- |
| 3DS scope | account-level, applies to every charge | per card fingerprint; repeat charges are silent |
| `card.three_ds_authenticated_at` | does not exist | exposed so tests can see why a challenge was skipped |
| Charge Schedules | exists, disabled for 3DS accounts | not implemented — recurring is the merchant's job |
| 0 THB charges | needs the account configured for 3DS validation | always allowed |
| Fees | real pricing per account | fixed 3.65 % + 7 % VAT |
| Refunds, transfers, sources, links, disputes, search | exist | not implemented |
| Idempotency | `ref_id` on a charge, "once per account"; replay semantics undocumented | `ref_id` replays the charge in its current state; a reused key with a different body is not rejected |
| `Idempotency-Key` header | not documented | honoured on `/charges` and `/customers` as a convenience — it protects you here and nowhere else |
| Webhook signatures | `Omise-Signature` | none |

Reasoning lives in [`docs/adr/`](./docs/adr) and the vocabulary in [`CONTEXT.md`](./CONTEXT.md).

## Development

```bash
go test ./...
go vet ./...
```

`internal/api/api_test.go` covers the 3DS-then-silent flow, single-use tokens, declines after a
challenge, validation and enrollment failures, both ACS modes, `Idempotency-Key` replay, capture,
webhooks, card management and pagination.
