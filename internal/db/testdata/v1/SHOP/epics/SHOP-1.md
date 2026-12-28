# SHOP-1: Checkout
<!-- Generated from ../data/SHOP-1.jsonl. Change it with the tracker CLI, never by hand. -->

> Sizes: S is about a day, M two to three days, L a week. A blocker holds up the tasks that depend on it.

Everything between the cart and the order confirmation.

- [x] <a id="shop-2"></a>**SHOP-2** - Cart page with quantity editing `M` · Quarter: Q3 · Done: 2026-08-24
- [x] <a id="shop-3"></a>**SHOP-3** - Guest checkout `M` · Depends: SHOP-2 · Quarter: Q3 · Done: 2026-09-09
- [ ] <a id="shop-4"></a>**SHOP-4** - Card payments through the payment provider · **[BLOCKER]** `L` · Depends: SHOP-3 · Quarter: Q3
- [ ] <a id="shop-5"></a>**SHOP-5** - Order confirmation email `S` · Depends: SHOP-4 · Quarter: Q3
- [ ] <a id="shop-6"></a>**SHOP-6** - Saved addresses for signed-in shoppers `M` · Depends: SHOP-3 · Quarter: Q4
- [ ] <a id="shop-7"></a>**SHOP-7** - Refunds from the order page `L` · Depends: SHOP-4, a finance sign-off on partial refunds · Quarter: Q4
- [ ] <a id="shop-8"></a>**SHOP-8** - Discount codes `M` · Quarter: Q4
- [x] <a id="shop-9"></a>**SHOP-9** `bug` - Totals round wrongly for three-decimal currencies `S` · Quarter: Q3 · Done: 2026-09-24 · Urgent
