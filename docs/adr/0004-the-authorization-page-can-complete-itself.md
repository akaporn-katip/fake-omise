# The Authorization Page can complete itself

Omise's test account auto-posts its ACS page: a browser sent to `authorize_uri` bounces through the
issuer's form and lands back on `return_uri` without the cardholder doing anything. Our Authorization
Page waited for a human to click **Authenticate**, so a browser-driven test that waits to return to
the merchant page hung until it timed out — the one journey a merchant's e2e suite most needs to walk.

We added an ACS mode (`-3ds-acs manual|auto`) rather than changing the page. In `auto`, the first
`GET` of a pending charge's `authorize_uri` completes the challenge and answers `303` to `return_uri`.
`manual` stays the default: the page a person can click is the one worth having by default, and it is
the only way to exercise the cardholder pressing **Decline**.

The alternative — an auto-submitting form or inline script in the existing page — was rejected. It
only works in a real browser, so it is untestable from Go without string-matching HTML, and it does
not help `curl`. Completing on the server is the same observable sequence for a browser.

## Consequences

- In `auto` mode a `GET` has side effects, which is unusual for a `GET` and deliberate: the real ACS
  page has them too, one redirect later.
- `auto` does not force success. The card still decides: a validation-failure card fails, and the
  browser is still sent back to `return_uri`, as a failed 3DS journey is.
- There is no way to exercise a cardholder-initiated **Decline** in `auto` mode. Use
  `POST /_fake/charges/{id}/authorize` with `outcome=fail`, which works in either mode.
