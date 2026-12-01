# Idempotency is `ref_id`; the `Idempotency-Key` header is an extension

A merchant asked us to honour `Idempotency-Key` on `POST /charges`, on the understanding that Omise
honours it. It does not, as far as its documentation goes: the mechanism Omise documents is a
**`ref_id` parameter** on charge creation — "Your idempotency reference ID, sent as `ref_id` when you
create the charge to prevent a retried request from creating a second charge … Each `ref_id` can be
used only once per account" ([charges API](https://docs.omise.co/charges-api)). No request header is
documented anywhere we could find, and the pages that would mention one do not.

So we implemented `ref_id`, which is the thing a biller can actually rely on in production, and
**also** honour the header, because merchant code written against gateways that do have one sends it
and a fake that ignored it would leave the retry path untested. The header is recorded as a deviation
rather than presented as fidelity: a biller whose only protection is the header is protected here and
nowhere else, and the README says so where someone deciding will read it.

Where both are present, `ref_id` wins: it is the parameter the real gateway will act on.

## Consequences

- `charge.ref_id` is returned only when one was sent, as Omise describes.
- A key is remembered per endpoint, and `/customers` honours the header too even though Omise
  documents no idempotency for customers at all. That is a convenience for test code, not a claim.
- What Omise does on a *reused* `ref_id` is not documented — replay, or an error? We replay the
  charge in its current state. If someone verifies the real behaviour against a test account and it
  differs, this is the decision to revisit.
- We store the identifier, not a copy of the first response, so a replay shows the charge as it is
  now. A charge that has since completed its 3DS challenge replays as `successful`, not `pending`.
