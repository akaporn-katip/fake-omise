# A decline happens after the challenge, not before

Omise's decline test cards are enrolled in 3-D Secure. Charge `4111 1111 1114 0011` against the test
account and the cardholder is sent to the issuer first; the charge comes back `pending` with an
`authorize_uri`, and only once the challenge completes does it fail with `insufficient_fund`. We
tested the card's decline code before we tested whether a challenge was needed, so the same number
failed at creation here and after a redirect there — one number, two journeys, which is exactly the
divergence a fake is supposed to remove.

`POST /charges` now tests the 3DS cases first and applies the decline code when the challenge
completes, alongside the cardholder declining and the validation-failure cards. A card that is not
enrolled — because its behaviour says so, because `-3ds off`, or because the request carried
`X-Fake-3DS: off` — still declines at creation, since there is no challenge to wait for. A 3DS
*enrollment* failure still fails at creation: enrollment is what did not happen, so there is no
issuer page to visit.

**A charge that passes its challenge and is then declined does not authenticate the Card.**
ADR-0001 puts a Card on file when its first charge succeeds, and this charge did not succeed; leaving
the Fingerprint unauthenticated also means a retry with the same number repeats the whole journey,
challenge included, which is what the merchant will see in production.

## Consequences

- A decline card needs a `return_uri` like any other enrolled card. Without one the charge fails with
  `payment_rejected` for the missing `return_uri` before the decline code is ever reached.
- A test that wants a decline without a redirect must turn the challenge off:
  `X-Fake-3DS: off` (or `-3ds off`) makes the card fail at creation.
- The decline code is not visible until the challenge finishes. `charge.create` carries a `pending`
  charge; `charge.complete` carries the failure.
