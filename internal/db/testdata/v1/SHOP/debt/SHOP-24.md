---
id: SHOP-24
title: Payment webhooks are processed twice on retry
type: debt
status: open
area: checkout
effort: M
opened: 2026-09-02
closed:
---
# Payment webhooks are processed twice on retry
<!-- Generated from ../data/debt.jsonl. Change it with the tracker CLI, never by hand. -->

The handler is not idempotent, so a provider retry can mark an order paid twice. Harmless today because the second write is identical, wrong as soon as a webhook carries a partial capture.
