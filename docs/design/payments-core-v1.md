# Payments core v1

Status: approved for v0.1, December 2026. This document keeps the why; the code is the what, and each section points to the files that hold it. New ideas go to section 10, not into v1. When the code proves this document wrong, the document is fixed in the same commit as the code.

Scope: the `payments` area of khazina, for the v0.1 release.

In short: a customer pays through a hosted checkout page; Fidraq talks to the merchant's own bank gateway and never holds money. Each payment has one try at a time, and Fidraq writes down "money may be moving" before asking the bank to charge, so even if a call times out or the server crashes, it can always find out what happened and never charges twice. Everything provider-specific stays inside one adapter per gateway, so adding a provider doesn't touch the core.

## 1. Context

Fidraq is open-source payment software that sits on top of the merchant's own bank gateway (MPGS today). The bank settles money directly to the merchant; Fidraq never holds funds.

The first payments code grew around invoices and around MPGS's 3-D Secure steps, and three problems came out of that:

- Invoices lived inside payments, mixing billing into the money flow.
- The service's methods were MPGS's steps (`PrepareCardAuthentication`, `AuthenticateCardholder`, ...), so every new provider would force a rewrite.
- Payment logic read the log of gateway calls to find out where a payment was.

The core was redesigned around those three: billing stays outside, the methods are provider-neutral, and an attempt's own row holds its state while the gateway log is only a log.

## 2. Goals and non-goals

Goals for v1:

- One-time card payments through a hosted checkout, also embedded in the merchant's page (5.13).
- Checkout sessions, also shared as one-time payment requests, and reusable payment links.
- No double charge, ever, including on timeouts, retries, double clicks and races.
- A reconcile job that resolves payments whose outcome is unknown.
- Adding a provider (Apple Pay, STC Pay, Benefit, CyberSource, ...) means writing a gateway adapter, not changing the core.

Non-goals for v1, each additive later because of how the core is shaped:

- Saved cards, mandates and recurring charges.
- Refunds and voids. Until then merchants use their bank's portal; Fidraq does not see those, so a refunded or voided payment still shows as succeeded.
- Billing (invoices, subscriptions) and integrations such as Zoho.
- Restricted API keys and key rolling: v0.1 has full-access secret keys only (6.4.2).
- Routing between several gateways for one currency.
- Payment links with a limited number of payments (section 10).
- Receipts for customers and "you were paid" emails for merchants (section 10). Until then the merchant sees payments, and who paid them (5.3), in the dashboard.

## 3. Vocabulary

| Term | Meaning |
|---|---|
| Account | One merchant business. Has a test and a live environment (`test`, `live`); test payments go through the bank's test merchant, and the two never share anything. |
| Gateway | The merchant's account at a provider (their MPGS merchant id and credentials). One row in `gateways`. |
| Gateway adapter | Our code for a type of gateway (`mpgs`). `gateways.type` says which adapter handles a gateway. Two banks' MPGS accounts are two gateways and one adapter. |
| Payment intent | What is owed: amount, currency, description, the caller's `external_id`. Paid at most once. |
| Payment attempt | One try to pay an intent with one payment method on one gateway. |
| Gateway request | A log entry for one HTTP call we made to a gateway. |
| Checkout session | The hosted page for one intent: URL, expiry, status. What the customer sees. |
| Payment link | A long-lived, shareable link. Each visit in a browser opens a new checkout session; a link preview opens none. |

## 4. Data model

The tables, constraints and indexes are in `khazina/internal/payments/store/migrations/` and `khazina/internal/identity/store/migrations/`. The shape:

```
identity:  organizations ─ accounts ─ users, members, sessions, api_keys
payments:  gateways ─ gateway_routes
           payment_links ──▶ checkout_sessions ──▶ payment_intents ──▶ payment_attempts
           gateway_requests (log), events ──▶ webhook_deliveries ──▶ webhook_endpoints
           idempotency_keys, account_settings, payment_method_domains
```

Every table carries `account_id` and `environment`, and every foreign key between them includes both, so the database itself makes it impossible to mix accounts or to mix test with live.

**One schema per area.** `identity` and `payments` each own a Postgres schema with their own migrations, queries and sqlc config, and River has `river`; nothing lives in `public`. Each area's sqlc sees only its own migrations, so a payments query that names `organization_members` does not compile. The one link across the wall is a foreign key from payments to `identity.accounts(id)`, so an account cannot vanish under its payments. Migrations run when khazina starts (section 9). Tests clone a fresh database per test from a migrated template named by a hash of every migration, so tests never share rows and never re-run migrations (`internal/testutil/db.go`).

**Enums for closed lists, text for open ones.** Statuses and fixed types are Postgres enums, because these lists only grow and sqlc turns them into Go types. Currencies and failure codes stay text: the Go money package owns the list of currencies (5.14), and failure codes grow with every adapter.

### Payment attempt statuses

Provider-neutral, so no adapter's steps leak into the core:

| Status | Meaning |
|---|---|
| `created` | The attempt exists; nothing sent yet. |
| `requires_action` | The customer must do something; `next_action` says what. |
| `processing` | Waiting on the provider. |
| `capturing` | Money may be moving. |
| `succeeded` | Paid. |
| `failed` | Declined or errored; nothing was charged. |
| `expired` | Time ran out. |
| `canceled` | A decision made it unnecessary; `cancellation_reason` says which. |

An adapter's own step (for MPGS, "waiting for the authentication result") lives in `gateway_data`, not in this list.

`expired` is the clock (the customer left), `canceled` is a decision, and a gateway call timing out is not a status at all: during capture the attempt stays `capturing` until reconcile finds out (5.2). A canceled attempt always says who decided, enforced by a check: `merchant_canceled` (the merchant or the API canceled the session or intent) or `customer_canceled` (the customer stopped, switched method, or took over from another tab, 5.4).

`payment_method_type` (`card`) is the kind of method an attempt uses. A wallet such as Apple Pay will be a card payment that names its wallet, as Stripe and the Mastercard Gateway model it, not a method of its own. The name `payment_method` is kept free for the saved cards and wallets that come later.

### Payment intent statuses

The intent follows its attempts: the same transaction that moves an attempt moves the intent (6.3). The only direct moves are canceling it (the merchant) and expiring it (its session expired).

| Status | When |
|---|---|
| `requires_payment_method` | No attempt yet, or the last one failed, expired or was canceled. |
| `requires_action` | An attempt is waiting on the customer. |
| `processing` | An attempt is created, processing or capturing. |
| `succeeded` | An attempt succeeded. |
| `canceled` | It will never be paid; `cancellation_reason` says why. |

The reason is stored, not worked out from the attempts: `merchant_canceled`, or `expired` when its checkout session expired unpaid (as Stripe's [PaymentIntent](https://docs.stripe.com/api/payment_intents/object) does).

### JSON fields on attempts

The Go types are in `khazina/internal/payments/gateway/step.go`.

- `gateway_data` is the adapter's private state between steps, versioned with `"v"`. The core stores and returns it without looking inside (the Memento pattern). Rules: anything the core needs comes out as its own field instead; no card data or credentials ever go in it; an unknown `v` is a loud error, never a guess. MPGS keeps the challenge it returned there, because reading a pending authentication back gives no challenge data (confirmed on the sandbox), so a second `Continue` before the customer answers can still show it.
- `next_action` is what the customer must do now, saved so a reload or a custom UI can show it again. It is a tagged union, like a protobuf `oneof`: the one field set is the kind. The kinds describe how the page shows the next screen, not which gateway asked for it, so a new gateway usually needs no new kind:
  - `form_post`: post these fields to this URL in a frame. MPGS's challenge is the issuer's ACS URL with `{"creq": ...}` ([Authenticate Payer](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Authenticate%20Payer.html)); CyberSource's step-up is the same kind ([step-up iframe](https://developer.cybersource.com/docs/cybs/en-us/payer-authentication/developer/all/rest/payer-auth/pa2-ccdc-stepup-frame-intro.html)).
  - `redirect`: open this URL. Stripe's `redirect_to_url` ([3DS flow](https://docs.stripe.com/payments/3d-secure/authentication-flow)) and Checkout.com's `_links.redirect` ([Payments API](https://www.checkout.com/docs/payments/accept-payments/accept-a-payment-using-the-payments-api)) are this kind, and so are Benefit and KNET later.

  - `device_check`: post these fields to this URL in a hidden frame, so the bank can read the device before it decides on a challenge (the 3-D Secure Method step). It carries a wait limit of at most 10 seconds. MPGS asks for it when the card's bank wants it; if the page never reports back, a job carries on without it (6.11).

  MPGS's ready-made HTML snippet is not stored: it does what the form post does, and one way to render keeps every client simple. Payloads only a gateway's own SDK can read (Stripe's `use_stripe_sdk`) are never used. Later kinds are additive, such as `enter_otp` (STC Pay). See `khazina/internal/payments/gateway/step.go`.
- `payment_method_details` is what we show, normalized by the adapter, and also a tagged union matching `payment_method_type` (`card` now). `local_brand` names a domestic network on a co-badged card (`mada`) so the pages can show its logo; `country` is the issuer's country, which MPGS returns only in the PAY answer, so it is filled in when the capture returns. A step's details replace the stored ones whole, so an adapter always returns everything it knows, never only the new field.

Naming: columns of `gateways` are not prefixed (`gateways.type`); columns elsewhere that refer to a gateway are (`gateway_id`, `gateway_data`).

### Rules the database enforces

Every one has a name, and `khazina/internal/payments/store/rules_test.go` tries to break each and checks that name, so a test cannot pass because some other rule refused the row.

- At most one active attempt per intent: an intent has one try at a time.
- At most one attempt per intent is `capturing` or `succeeded`. The first rule already implies it; it stays as a cheap second guard against double charges.
- Each currency goes through at most one gateway per account and environment, and only a verified, not deleted gateway of that same account and environment. Postgres has no conditional foreign key, so `gateways.routable` is a generated column and a route's foreign key includes it. Activating a gateway moves its currencies to it in the same transaction, so switching gateways never leaves a gap where payments stop.
- An attempt has no amount of its own: it always charges its intent's amount and currency, so the two can never disagree.
- Amounts are positive; every ending status has its timestamp; a `capturing` or `succeeded` attempt has `capturing_at`.
- Idempotency keys (6.4) are unique per account and environment, printable ASCII, and expire.
- A gateway request tied to an attempt is also tied to that attempt's intent.

One rule lives in code: an intent takes at most 10 attempts (5.11), counted under the intent's row lock when an attempt is inserted (6.3).

### Indexes

Each index serves one screen or job; the migration names them. The reasons worth keeping:

- The payments list is ordered by `created_at DESC, id DESC`, with a second index for filtering by status, because the dashboard opens on succeeded payments: every click on a link leaves an unpaid intent behind. On 200,000 rows the list ran in 0.1 ms instead of 9.8 ms.
- Reconcile reads a partial index of attempts that are `capturing` right now, so it stays tiny. Its clock is `capturing_at`, set once, not `updated_at`, which any later write would reset.
- `external_id` is indexed but not unique: one order may need several intents (a canceled one, then a new one). Merchants avoid duplicates with an `idempotency_key` (6.4).

## 5. Flows

### 5.1 A card payment

```mermaid
sequenceDiagram
    participant B as Browser
    participant F as Fidraq
    participant M as MPGS
    participant I as Card issuer

    B->>F: open /c/cs_x
    F-->>B: the checkout page, no gateway call
    B->>F: prepare the card form
    F->>M: Create Session
    F-->>B: MPGS session id, the page mounts MPGS's card fields
    B->>M: card details, typed into MPGS's fields
    B->>F: Pay (intent, card token, browser details, request id)
    F->>M: Retrieve Session (brand, last 4)
    Note over F: insert the attempt
    F->>M: INITIATE_AUTHENTICATION
    opt the bank wants a device check
    F-->>B: device check in a hidden frame
    B->>I: device data
    B->>F: done, or a job carries on after the wait limit
    end
    F->>M: AUTHENTICATE_PAYER
    F-->>B: 3-D Secure challenge
    B->>I: challenge
    I-->>B: done
    B->>F: the bank's return, through MPGS
    F->>M: read the authentication result
    Note over F: commit "capturing" before the call
    F->>M: PAY, transaction id "capture"
    M-->>F: approved
    Note over F: attempt succeeded, intent succeeded, session complete
    F-->>B: paid
```

Opening the checkout page never calls the gateway. WhatsApp and other apps fetch a shared `/c/cs_...` link to draw a preview, and crawlers fetch it too; neither should cost the merchant a gateway call. The page asks for the card form separately, and only then does Fidraq create an MPGS session. The methods offered come from the gateway the session's currency is routed to (6.10).

Card numbers go from the customer's browser straight into MPGS's own fields and never reach Fidraq. That keeps our PCI DSS scope small. What we get back is a session id that MPGS has filled with the card.

When the customer presses Pay, Fidraq checks the card token with MPGS before anything exists, so a bad token is refused without leaving a row behind. Then it inserts the attempt in one transaction that locks the intent and checks everything again: the gateway call took time, and the intent may have been canceled or paid meanwhile. The amount always comes from the intent, never from the browser. A repeated request id returns the attempt already made, so a double click never even reaches these checks (6.4).

3-D Secure is two MPGS calls in a row. If the bank approves without a challenge, the attempt goes straight to capture. If MPGS cannot say yet, the attempt waits as `processing` and the page asks again. The bank's return URL (`/c/cs_x/attempts/att_y/return`) needs no other proof: it makes Fidraq read the result from MPGS again and gives an unanswered challenge 20 seconds to get one (6.3), so the worst a forged call can do is end an open challenge with nothing charged (5.10).

Once the customer is authenticated, capture runs in the same call, with no extra trip through the browser. The move to `capturing` is committed before PAY is sent. That one rule is what makes 5.2 work.

The code: `payments/attempts.go` (creating and moving attempts), `payments/moves.go` (the only place states change), `payments/mpgs` (the MPGS adapter).

### 5.2 When capture gets no answer

```mermaid
sequenceDiagram
    participant F as Fidraq
    participant M as MPGS
    participant R as Reconcile job

    Note over F: attempt committed as capturing
    F->>M: PAY, transaction id "capture"
    M--xF: timeout
    Note over F: attempt stays capturing, the customer sees "Confirming your payment"
    R->>M: Retrieve Transaction (order = attempt id, transaction "capture")
    M-->>R: approved, declined, or not found
    Note over R: succeeded or failed (not found for 10 minutes: processing_error)
```

If PAY times out, the attempt stays `capturing`, because it was committed that way before the call. The customer sees "Confirming your payment", and no other attempt on the intent can capture. Every minute, the reconcile job asks the gateway about attempts that have been capturing for over a minute and settles them. If the gateway can't answer, the job tries again later. An hour after the move to `capturing`, a check scheduled in the same transaction alerts a person (`capture_unresolved`) if it still isn't settled.

A timeout before capture moves no money, so that attempt simply fails and the customer tries again.

The rule this rests on: **an adapter must be able to find the payment from the attempt alone**, without anything saved before the call.

- With MPGS we choose the ids. The order id is the attempt's plain UUID, not the `att_` form, because we have not checked that MPGS keeps mixed case apart. Inside the order, both authentication calls use the transaction id `auth`, and the payment uses `capture`. MPGS only needs ids to be unique within an order ([Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html): "Each transaction on the order must have a unique id that identifies that transaction", 1 to 40 characters). Reconcile reads it back with [Retrieve Transaction](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Retrieve%20Transaction.html).
- We never send the same transaction id twice. MPGS's docs don't say what a reused id does, and they say a failed operation needs a new id for any retry. So an attempt never retries inside itself: a failed capture fails the attempt, the customer's next try is a new attempt and a new order, and after a timeout reconcile only reads.
- A gateway that picks its own ids gets the attempt id as its merchant reference (CyberSource: `clientReferenceInformation.code`, checked), and reconcile searches by it.
- The merchant needs this id too, because refunds and voids happen in the bank's portal in v0.1. Each attempt carries it as `gateway_reference`, shown on the payment's page in the dashboard, ready to paste into the portal, and returned by the API. The intent's `external_id`, when there is one, goes to MPGS as `order.reference`, so the bank's reports match the merchant's orders. MPGS takes at most 40 characters there (checked on the sandbox), so a longer `external_id` is left out, never cut.

The code: `payments/jobs.go` (reconcile and the alert), `payments/mpgs/adapter.go`.

### 5.3 Payment requests and links

A payment request is a checkout session the merchant makes in the dashboard and shares as `/c/cs_...`, for example on WhatsApp. A session has one intent, and an intent is paid at most once, so a request opened by two people is still paid once (5.4).

A payment link can be paid many times. `/l/plink_x` is the checkout itself: the server draws the same page as `/c/cs_...`, with the summary, an empty slot for the payment element and a Pay button that waits for it, and creates nothing. A fetch that runs no script, as chat apps make to draw a preview, makes no session, so the merchant gets no `checkout_session.expired` webhook for a session nobody saw. Once the page is shown (not while a browser prerenders it or keeps it in a hidden tab), its script opens the link with a same-origin POST, which makes a fresh session with the link's fields and answers with its secret. The script mounts the payment element for it in place, where the element asks for the customer's details like on any checkout, and replaces the address with `/c/cs_...` (keeping `?lang=`), so a reload lands on the same session. The customer sees one page, and its language switch points at the new session. A failed open (the link turned off, no gateway for the currency, too many tries from the network) shows in the page's banner and Pay stays off. Without JavaScript the page says to turn it on, as the checkout does. Each customer gets their own session, so links stay out of the money rules entirely.

**Who paid.** A link paid fifty times would otherwise be fifty identical rows, so the checkout asks the customer who they are. The merchant chooses, per link or session, whether the name, email and phone are off, optional or required. Each is its own box, and the boxes live in one place, the payment element, which the hosted page, the embedded page and a merchant's own page all use, as Stripe's Payment Element does. A merchant who asks for the details on their own page turns those fields off and passes the values to `confirm({ customer })`; passing a value for a field the customer fills in the element throws a usage error rather than picking one quietly; a locked field is the merchant's own value, so passing the same value again is fine and a different one is refused by the server. The element's `change` event is `complete` only once the card and every box it shows are right. The default is the name and the email, both required, and no phone: Visa's 3-D Secure rules want an email or a phone, and Stripe Checkout also asks for the email by default and the phone only when turned on. A field the merchant filled in when making a session is locked: the element shows it read-only and the customer fills in the rest, as Stripe does with `customer_email`. On a link, nobody vouches for what the customer types, so it is a label for the dashboard, not an identity; a merchant matching payments to their own orders uses `external_id`.

What the customer types is stored on the attempt, never written back to the session, so the session keeps only what the merchant locked, and a reload refills the form from the latest attempt. Descriptions may run over several lines. Every other text is one line, and control and bidirectional-override characters are refused everywhere, so a description can't disguise itself on the page or in the dashboard.

Making a session or a link, or opening a link, is refused when no gateway is active (`NO_ACTIVE_GATEWAY`) or none takes the currency (`CURRENCY_NOT_ACCEPTED`). Otherwise the customer would land on a page with nothing to pay with. The customer is told the shop can't take card payments right now, never what the merchant should set up.

The code: `payments/links.go`, `payments/fields.go`, `payments/payers.go`.

### 5.4 Two tabs on one session

An intent has one active attempt at a time. When a second tab, maybe another person's phone, opens the session while an attempt is active, it shows that attempt and says a payment is already in progress. It offers two choices:

- **Wait:** the page follows the session and shows the result.
- **Pay here instead:** the other attempt is canceled and this tab starts its own, in one call and one transaction. The call names the attempt it is replacing, so a tab can only take over the attempt it saw. Refused while that attempt is capturing, because money is moving.

If two tabs press Pay at the same moment, the database lets one win, and the other is shown the winner's screen.

Anyone holding the session URL can take over, so someone could keep interrupting another person's attempt. That is a nuisance, not a way to move money wrongly (5.10). Session URLs are meant for one payer.

### 5.5 Canceling

The merchant cancels intents and sessions, never single attempts. Canceling an intent cancels its open attempts in the same transaction.

Each intent has one owner, and only the owner ends it. An intent made by a checkout session belongs to the session, so canceling it directly is refused with "cancel the checkout session instead". This is Stripe's rule too ([Checkout Session](https://docs.stripe.com/api/checkout/sessions/object): "You can't confirm or cancel the PaymentIntent for a Checkout Session").

Canceling is refused while an attempt is capturing or after one succeeded: money that is moving or paid can only be refunded. Cancel and capture both lock the intent, so exactly one of them wins.

### 5.6 Expiry

- An attempt has 15 minutes from its start, or until its session ends if that is sooner. When the customer comes back from the bank, that end moves closer, to 20 seconds after their return (6.3). Every call checks the time as well, so an attempt past its end is refused even before the job runs.
- What it ends as depends on where it was. From `created` or `requires_action` it is `expired`, with no event. From `processing` it is `failed` with `authentication_unavailable`, and the merchant gets `payment_intent.payment_failed`. Up to v0.1.0-rc.6 that one also expired with no event.
- An attempt still `created` two minutes after it started is failed. Starting one is two gateway calls of at most 30 seconds each, so if it is still `created`, the server died in the middle. Nothing would ever resume it, and it would block the intent. Failing it is safe because no money call happens before capture. If the late answer turns out to say the payment went through, Fidraq alerts a person (`capture_after_end`) to refund it.
- A session expires after 24 hours by default, or sooner if its link ends sooner. The merchant can choose anything from 15 minutes (one attempt's life) to 30 days, for example for a payment request that waits a week.
- Reading a session applies its expiry too, in the same locked transaction the job uses, so nobody ever sees an open session that is already over.
- When a session expires unpaid, its intent is canceled and its open attempts expire. A capturing attempt is left to reconcile.

The code: `payments/endings.go`, `payments/jobs.go`.

### 5.7 Apple Pay (v0.1.1)

Apple Pay comes through MPGS in the next release. The plan:

- The button shows only when the device supports Apple Pay and the gateway takes it.
- Apple's merchant validation goes through our server, which holds the merchant identity certificate. The certificate never leaves the server.
- After Face ID or Touch ID, the browser sends the payment token to our server, which makes the attempt and passes the token to MPGS. Only card numbers typed into MPGS's fields ever go straight from the browser to MPGS.
- The token travels in the body of our call to MPGS, so the request log's body redaction ships with it: the token is never written to the log.

### 5.8 Other outcomes

| What happens | The result |
|---|---|
| The card is declined | The attempt fails with our stable `failure_code` and the gateway's own code; the gateway's full answer is in the request log. The customer can try again. |
| The bank approves without a challenge | No challenge screen; the attempt goes straight to capture. |
| The customer fails or cancels the OTP | The attempt fails; they can try another card. |
| The customer closes the tab during 3-D Secure | The attempt expires after 15 minutes. |
| The bank sends the customer back and never gives an answer | The attempt fails 20 seconds after the return; they can try again (6.3). |
| The customer comes back from the bank after the attempt expired | Refused; the page shows the session again so they can retry. |
| A double click on Pay, or a network retry | The same request id returns the same attempt. |
| The session was already paid | The page says it's paid. No form. |
| The session expired or was canceled | The page says so. For a link, opening it again makes a fresh session. |
| The link is off or expired | Its page says why and has no Pay button. |
| The merchant cancels while the customer is paying | Allowed before capture; the page shows it canceled. Refused during or after capture. |
| The gateway is down while preparing | That method shows as unavailable; nothing is created. |
| The intent already has 10 attempts | Refused; the customer is told to ask the shop for a new link (5.11). |
| The server dies while starting an attempt | The attempt fails after two minutes; the customer can try again. |
| The gateway is down during 3-D Secure | No money can move before capture, so the attempt fails and the customer can retry. |
| The gateway is down during capture | 5.2: the attempt stays capturing and reconcile decides. |
| The customer tries again with a card | The page keeps one MPGS session and saves the card form into it again on every Pay, which puts the security code back. MPGS's docs don't say whether a session can serve two orders. On the sandbox a session that already paid keeps the card but not its code: it authenticates, but its PAY is refused ("A CSC value is required"). So a token whose session holds no code is refused before an attempt is made (6.2, `Inspect`). |

### 5.9 What the page shows

Every attempt status has a screen and a way forward, whether the page is our hosted checkout or a merchant's own:

| Attempt | The customer sees | The customer can |
|---|---|---|
| none yet | the card form | pay |
| `created`, `processing` | "Verifying your card..." | wait; in `processing` also cancel, so a gateway that keeps saying "check later" can't hold them for 15 minutes |
| `requires_action` | the bank's challenge | complete it, or cancel |
| `capturing` | "Confirming your payment...", with no cancel | wait |
| `succeeded` | the success screen | nothing more |
| `failed` | what went wrong, in plain words ("Card declined") | try again |
| `expired`, `canceled` | "This attempt ended" | try again |

- While an attempt is open, the page checks it every two seconds, which only reads our database. While it is `processing`, the page also asks the gateway again at most every five seconds (6.8).
- Nothing is canceled behind the customer's back. Only the cancel button, switching method, or taking over cancels an attempt; a closed tab's attempt just expires.
- Any tab, reload or other device opens straight on the active attempt's screen: a challenge reopens after a reload, a capture shows the confirming screen, and any other tab or device says the payment is in progress elsewhere. Only one tab of a browser shows a challenge: it holds a [Web Lock](https://developer.mozilla.org/en-US/docs/Web/API/Web_Locks_API) on the attempt, so a duplicated tab, which copies the first one's storage, doesn't open it again. Opening never creates an attempt, only Pay does, and nothing about an attempt goes in the URL.
- A reopened challenge has a Start again button, in case the bank refuses a second open. On the Credimax sandbox a challenge reopened in a new tab still worked, but the sandbox is not a real bank (MPGS: the test cards "do not replicate the behavior of Access Control Servers"), so the button stays.
- A challenge left alone may never answer: on the sandbox, one left for 12 minutes sent nothing back. So the page never waits on the bank. The challenge always has its cancel button, and an abandoned attempt expires after 15 minutes. Once the customer is back from the bank, the page shows that it is checking, with a cancel button, and the server ends the attempt if no answer comes (6.3).

### 5.10 Who can act on a session

Each session has a client secret, `cs_..._secret_...`, as Stripe's Checkout Sessions do. It is the only key to the checkout API: the bare session id opens nothing, because merchants log ids and pass them around. The secret is never stored. It is the session id plus an HMAC of it, keyed from `ENCRYPTION_KEY`, so it can be checked and handed out again without a column, and changing the key turns every secret off at once.

Holding the secret lets someone see the shop, amount and description, pay, see a challenge without being able to pass it, ask Fidraq to re-read a result, or take over an attempt that isn't capturing. None of that can move money wrongly: the gateway and the database decide every outcome.

- A hosted session's secret is in its page, so the URL is the key, as with Stripe Checkout. The API never returns it for hosted sessions.
- An embedded or elements session's secret goes to the merchant's server, which puts it in its own page for fidraq.js. It never goes in a URL.
- Browsers may call the checkout API only from the checkout's own origin. A merchant's page never calls it directly: fidraq.js talks to our frame, and the frame calls the API (5.13).
- Every call to the checkout API also carries the merchant's publishable key (6.4.2), which must be the key of the session's own account and mode. The key adds no secrecy, since whoever holds the secret got the key from the same page. It says whose page this is before anything is paid, and it catches a test integration pointed at a live session on the first load. Fidraq's own pages (the hosted page, the element and challenge frames, the bank's return) are opened by their address and carry no key; the hosted page gets its session's key from the server.

Attempts are not tied to the browser that started them. The bank's return happens inside the bank's frame, where browsers often block cookies, so a cookie-bound secret would break real payments. The return URL carries the ids instead. It re-reads the result and starts the short wait of 6.3, and can do nothing else.

The code: `payments/secrets.go`, `payments/access.go`.

### 5.11 Limits

Anyone with a URL can reach the checkout and link pages, so v0.1 ships with limits. Without them, a link is a free card-testing tool against the merchant's merchant account, and one script could fill the database or flood the gateway.

| Limit | Where |
|---|---|
| 10 attempts per intent, ever | in the insert transaction, under the intent's lock; not per IP, so a new address doesn't help |
| opening a link: 10 a minute per IP (`LINK_OPENS_PER_MINUTE`) | checkout transport |
| the checkout's calls and pages: 30 a minute per IP and per session (`CHECKOUT_CALLS_PER_MINUTE`) | checkout transport |
| link preview pictures: their own per-IP limit | checkout transport |

- A call spends from its session and its IP only when both allow it, so one hammered session on a shared network (a mall's Wi-Fi, a carrier's NAT) doesn't lock out everyone else behind that address.
- IPv6 is counted per /64, because one home or phone usually gets a whole /64.
- Each limiter tracks at most 100,000 keys. When full, idle ones go; if none are idle, new visitors are refused and known ones keep working. Memory stays bounded during a flood.
- The counters live in memory in each pod, so with several pods the real limit is a little higher. That is fine for stopping abuse; a shared store can replace it later. The client's address comes from a proxy header only when the proxy is listed in `TRUSTED_PROXIES`.
- Polling an attempt reads one row by its key, so it has no limit of its own.

The code: `transport/ratelimit`, `transport/middleware`.

### 5.12 Hosted pages

The hosted checkout is server-rendered with small scripts and no build step. It is built on fidraq.js like any merchant's page, so our own page is the first merchant.

| Route | What it is |
|---|---|
| `/c/{session}` | A hosted session's page. Draws the whole first screen and never calls the gateway. |
| `/e/{session}` | An embedded session's page, made to sit inside the merchant's page. It waits for fidraq.js to hand it the secret. |
| `/c/{session}/element`, `/c/{session}/challenge` | The payment element and the 3-D Secure frame (5.13). |
| `/c/{session}/attempts/{attempt}/return` | Where the bank sends the customer after 3-D Secure. It trusts nothing it was posted: it notes that the customer is back (6.3) and re-reads the result. |
| `/l/{link}` | The link page: the checkout's own page with no session yet. Its script POSTs to the same address, which makes a session and answers with its secret, then mounts the payment element and moves the address to `/c/{session}`. An inactive or expired link shows that it isn't available. |
| `/l/preview` | The dashboard's live preview of a link being edited (5.13). |
| `/c/{session}/image.png`, `/l/{link}/image.png` | The picture WhatsApp and other apps show for a shared link, drawn in Go. It shows the state the page shows, from the same screen and icon: the dot in the amount is vermilion while it can be paid, green once paid, amber while the merchant can't take cards, and dark once it is over (expired, canceled, link unavailable). The page's end screens use the same colours from the same brand tokens. The page names the picture with a version of what it draws, so an app that reads the page again after a change gets the new picture. A preview already sent in a chat keeps its old picture, and apps that cache a page's preview by its address may show the old one until they read the page again. |
| `/v1/fidraq.js`, `/v1/fidraq.d.ts` | The SDK and its types. |
| `/assets/v1/{name}` | Scripts and styles at one address per major version, as Stripe serves `js.stripe.com/v3`. |
| `/assets/flags/{hash}/{country}.png` | The phone box's flags, drawn by `mise run gen:flags` from the flag-icons package diwan pins, at 60×45 for a 20×15 box. The hash covers every flag, so each is cached for a year. A page whose flags a newer release no longer has shows the dial code alone. |

- Nothing on the first screen moves while the card form loads. The server knows which details the session or link asks, so the hosted and embedded pages draw the payment element's final shape from the first paint: the detail boxes with their labels, the card block from the same `cells.css` rules the element uses, and the name field under it, as a placeholder that shimmers once the script runs (still for reduced motion). The element's frame loads hidden on top of it and takes its place when it is ready, at the same size. The hosted page writes that frame into its HTML so it starts loading at once; the embedded page leaves it to its script, because Chromium lays out a framed page before its stylesheet arrives as soon as the page holds a frame of its own, and the checkout would then jump from the browser's bare style to its own. An e2e test measures the layout shift of the link page, the checkout and the embedded checkout with the merchant page around it, on a phone and a desktop, in English and Arabic, and fails at 0.01.
- During a rolling deploy a page from one release can load scripts from another, so within a major version scripts, markup and the page's data only ever change in ways every release understands. Assets are served with an ETag and no-cache, so a new release reaches browsers at once.
- Every page sends a strict `Content-Security-Policy`. The only outside origin it allows is the gateway's own, read from its stored settings.
- `Referrer-Policy: same-origin` keeps the session id from leaking to the gateway's scripts or the bank. `no-referrer` would be stricter, but it makes browsers send `Origin: null` on the page's own form, which Safari before 16.4 couldn't prove was same-origin.
- The footer says "Powered by Fidraq" and links to the operator's terms and privacy pages, as Stripe Checkout's does: links only, no checkbox. The operator sets one address per language for each page (LEGAL_TERMS_URL_EN and _AR, LEGAL_PRIVACY_URL_EN and _AR, or `legal.terms` and `legal.privacy` in the chart). English is required once a page is set, Arabic falls back to English, and the terms and privacy pages come together or not at all. The footer links the address for the page's language. With none set the links are hidden, so a self-hosted checkout never shows Fidraq's own terms. Hosted Fidraq sets them to its pages on fidraq.com.
- Language: `?lang=` wins over the browser's. The copy lives in `transport/checkout/pages/locales/{en,ar}.toml`, and tests keep the two files on the same keys, render every page in both languages, and fail on any missing or unused text.
- The page never makes a second attempt by accident. A Pay click after an unclear failure sends the same request with the same request id; a changed field is a new request. Answers about an attempt the page has already moved past are dropped.
- The phone box has a country picker in front of the number, as Stripe's does: a native select with the flag and dial code. It sits in the payment element with the other boxes. The server picks the first country (the number's own when there is one, else the currency's country when only one country uses it, else Saudi Arabia, through `pkg/phone`) and draws it, so the box is right before any script runs. `phone.js` comes after the element has loaded: it fetches the country table the server builds from the phone library (`/assets/v1/phones.json`), names every country with the browser's own `Intl.DisplayNames`, loads the one flag shown, and follows a number typed or pasted with `+` or `00`. A code typed or pasted with `+` or `00`, or filled by the browser, moves into the picker and leaves the national number in the box, as Stripe's does; a code no country uses (such as `+800`) stays in the box. Countries that share a code (`+1`, `+7`, `+44`, `+262` and others) are told apart with the library's own rule, shipped in the table: leading digits where the country has them, else the full number patterns, after the trunk prefix is stripped the way the library strips it. So a whole number always shows the country the server will read; a test runs the same rule against the library on every example number. While the number is still incomplete, the country the customer picked stays. The element sends the number with the picked code in front unless it has its own, and the server reads it and has the last word.
- The client's IP comes from one middleware, through `TRUSTED_PROXIES`. The dashboard's calls pass two proxies, the cluster's ingress and diwan's Caddy, so both must be listed; otherwise every visitor shares one address and one limit.

The code: `transport/checkout`.

### 5.13 UI modes and fidraq.js

A session's `ui_mode` says who draws the page, as in Stripe:

| `ui_mode` | The page | `client_secret` returned | `return_url` |
|---|---|---|---|
| `hosted_page` (default; the dashboard and links use it) | Fidraq's page at `/c/cs_...` | no | optional |
| `embedded_page` | Fidraq's page inside the merchant's, at `/e/cs_...` | yes | required |
| `elements` | the merchant's own page, with our payment element | yes | required |

`return_url` is where the customer lands after paying. It is `https`, or `http` only for localhost, and `{CHECKOUT_SESSION_ID}` in it becomes the session id. There is no `cancel_url`: the shop gets the session id either way and must ask the API whether it is paid, since anyone can type a return address into a browser. One can be added later without breaking anyone. Each page answers only its own mode, so an embedded session never opens as a page anyone with its id can load.

**fidraq.js** is one script served by the Fidraq server itself, so it always matches the API, with TypeScript types beside it. Both allow any origin, so merchants can load them with subresource integrity.

```js
const fidraq = Fidraq('pk_test_...', { locale: 'ar' })
const checkout = await fidraq.initCheckout({ clientSecret })
checkout.createPaymentElement().mount('#payment')
const result = await checkout.confirm({ customerDetails: { name } })
```

Everything the customer can cause comes back as a result or an event, with the message in their language; only a coding mistake, like mounting twice, throws. Appearance takes a fixed list of variables (colours, font, radius), never CSS, so a merchant can't style their way into the card fields.

**The publishable key** is the first argument and is required, as in `Stripe(publishableKey, options)` ([Stripe.js](https://docs.stripe.com/js/initializing)). fidraq.js checks only that it is a string starting with `pk_test_` or `pk_live_` and throws a `FidraqUsageError` (`invalid_publishable_key`) otherwise, so the rest of the key's shape is the server's business and can change without a new script. The server's answer to a wrong key (6.4.2) reaches the merchant's page as the element's `loaderror`, with the code `publishable_key_invalid` or `publishable_key_wrong_mode`, and `confirm` answers with the same error from then on. The embedded page shows the same message inside its frame and logs it in the merchant page's console. A key with a space or a character that cannot travel in a header is refused by `Fidraq()` itself.

**The element is our frame.** fidraq.js never runs gateway code on the merchant's page and never calls the API. It mounts a frame from the checkout's origin, hands it the publishable key and the secret by `postMessage`, and the frame loads the gateway's own card fields through a driver chosen by the gateway. The card form is a typed `oneof`, one message per kind of form, so a gateway can never send a form the page doesn't know. A new gateway is a new driver, and merchants change nothing.

**3-D Secure** opens as a modal over the merchant's page, in a frame from our origin. The bank returns inside that frame, which tells fidraq.js. If a bank breaks out of the frame, the return page sends the customer to `return_url`, or back to the hosted page.

**Who may frame what.** Merchants list the sites allowed to show their checkout as payment method domains, per account and mode. Fidraq doesn't check ownership in v0.1: a domain only lets that account's own sessions be framed there, so adding someone else's site gains nothing. The pages enforce it with `frame-ancestors`:

| Page | May be framed by |
|---|---|
| hosted page | nobody |
| embedded page | the account's domains |
| element, challenge, return | the checkout itself for hosted sessions; also the domains for embedded; only the domains for elements |
| link preview | the dashboard only |

**The link preview** is the link page itself while the merchant edits a link: the same checkout template, and the same code that turns a link's choice of details into its first screen, so the boxes cannot drift. It shows the summary, the boxes the draft asks for (contact, the card block, the name on the card) as the server-drawn placeholder the real page paints before its card form loads, and the Pay button with the draft's amount, in the device's light or dark look like the real page. What it leaves out is the checkout's script and the card form, so it never opens a session and never calls a gateway. Which boxes to draw comes in the address (`name`, `email`, `phone`, each `off`, `optional` or `required`, read through the same rules as a link's `customer_fields`); when they change the dashboard loads a new preview in the background and swaps it in once the preview says it has shown the draft. The shop name, amount and description come by `postMessage`; the page accepts messages only from the dashboard's origin. Since those only ever come from the dashboard, no URL can make the checkout show a made-up shop or amount.

**Small things that help.** The element never moves the cursor while the customer types: the customer moves between boxes with a tap, Tab or the phone's next arrow. MPGS gives no sign that a field is complete, only that it is valid so far (measured with the test card 5123450000000008: its first 15 digits pass the Luhn check and MPGS calls them valid), so moving on for the customer races their typing and puts the last digit in the next box. The element moves the cursor only when the customer asks for it: in elements mode, where the card boxes show before the card form is ready, a box the customer put the cursor in early gets it once the form is ready, unless they have clicked or moved somewhere else since; Pay moves it to the box that needs fixing, and so does a merchant page that calls the element's focus(). Then it first gives its own page's focus to that field's frame and only then asks MPGS to focus the field. MPGS's script checks every 50 ms which of its frames has the page's focus and tells that frame to take the cursor; asking MPGS alone leaves the old frame holding the page's focus until the new one answers, so a check in that gap sends the cursor back to the field it came from. A field says what's wrong when the customer leaves it, not while they type. Fidraq always asks for the security code, so a card that has none printed on it cannot pay here. MPGS's card form treats it as optional and saves a card without one, so after saving the element reads the session's answer and, when the code is not in it, says so at the field and moves the cursor there instead of starting a payment.

The code: `transport/checkout`, `diwan` for the preview's sender, `payments/domains.go`.

### 5.14 Currencies

Any ISO 4217 currency can be charged once an active gateway accepts it. The list and its minor digits (BHD 3, SAR 2, JPY 0) are ISO's own: `khazina/internal/pkg/money/iso4217.xml` is the file SIX publishes for ISO, and `mise run gen:currencies` turns it into a Go map and a TypeScript table, so the server and the dashboard always agree. Funds, metals and codes without minor digits (XAU, XDR) aren't money a card can pay and are left out.

A withdrawn currency stays in the table, marked withdrawn, so old payments still read with the right digits. If ISO ever changed a current currency's digits, the generator refuses, because stored amounts would then read wrong; that needs a migration and a person. The list is code, not a table: currencies change a few times a decade, and a release is the right way to ship that. Amounts are stored in minor units with their currency and shown with ISO's digits, never with what a browser or a gateway thinks.

## 6. Interfaces

### 6.1 Services

Payments is one Go package, `khazina/internal/payments`. `payments.New` builds one shared core and hands out a small struct per resource. Each struct is a door: it checks who is calling, then uses the core. The interfaces are in `interfaces.go`, with plain Go request and response types. They are internal and free to change; the protos (6.4) are the public contract.

| Door | Interface | For |
|---|---|---|
| `Intents` | `PaymentIntentService` | reading, listing and canceling payments; creating, reading, continuing and canceling attempts; the attempt timeline and the gateway request log |
| `Sessions` | `CheckoutSessionService` | checkout sessions, the customer's view of one, preparing a method's form, checking a client secret |
| `Links` | `PaymentLinkService` | payment links, the link page, opening a link into a session |
| `Domains` | `PaymentMethodDomainService` | the sites allowed to frame the checkout (5.13) |
| `Settings` | `PaymentSettingsService` | the default currency and the currencies an account can charge |
| `Events` | `EventService` | reading events and catching up (6.4.3) |
| `Webhooks` | `WebhookEndpointService` | webhook endpoints, their secrets and deliveries (6.4.3) |
| `Gateways` | `GatewayService` | connecting and routing gateways (6.10) |
| `Notices` | `GatewayNotificationService` | notifications sent by a gateway (6.8.1) |
| `Activity` | `ActivityService` | the dashboard's Home summary |
| `Jobs` | none | River workers (6.11); they take no caller |

In v0.1 every intent is made by a checkout session. There is no way to create an intent on its own, because an attempt needs a session to be paid through.

**Callers.** Every call has a caller. The transport turns the request's credential into one and puts it in the context (`caller.go`):

| Caller | Who | May do |
|---|---|---|
| `Customer` (session id, the request's `Origin`) | the payment element, holding a client secret | read that session's view, prepare a method, and create, read, continue and cancel attempts on that session's intent |
| `User` (user id) | a person signed in to the dashboard | everything their role allows, on every account of their organizations, in both modes |
| `APIKey` (key id, account, mode) | a merchant's server | payments work on one account in one mode (6.4.2) |
| `Visitor` | the link page | show a link's page and open it |

`User` and `APIKey` are both a `Merchant`. A customer's call is refused for a merchant and a merchant's call for a customer, as not found.

**Access.** Each door loads the row, then checks access in one place (`access.go`). For a merchant, payments asks identity for a `Scope`: the accounts the caller reaches and what they may do on each. Only identity builds one, from the user's roles or from the key. Reads filter by the scope's accounts in SQL, so no query can forget who is asking, and a removed member loses access at once.

- A row the caller may not see is `ErrNotFound`, so nothing leaks. That includes another account's row, and for a key, a row in the other mode.
- A row the caller may see but not change is `ErrForbidden`: `ROLE_NOT_ALLOWED` for a user, `DASHBOARD_ONLY` for a key.
- A customer's call from a browser on any origin other than the checkout's own is `ORIGIN_NOT_ALLOWED` (5.10).
- A customer's call names its merchant with a publishable key. Transport decodes it and puts the account and mode it names on the caller; `access.go` compares them with the session beside the origin rule. No key is `PUBLISHABLE_KEY_REQUIRED`, a malformed key or another account's is `PUBLISHABLE_KEY_INVALID`, and the other mode's is `PUBLISHABLE_KEY_WRONG_MODE`. Fidraq's own pages say so explicitly (`OwnPage`), so a caller built without a key is refused rather than let through.
- For customers and visitors, payments asks identity only whether the row's account still exists. Payments never reads identity's tables.

The core (the unit of work, capture, the adapters) never sees a caller.

**Permissions.** Roles grant permissions, and payments asks for a permission, never a role, so this table can change without touching payments. It is `khazina/internal/identity/permissions.go`:

| Permission | Owner | Admin | Member | API key |
|---|---|---|---|---|
| View payments, sessions, links, settings, events | yes | yes | yes | yes |
| Manage payments (sessions, links, canceling) | yes | yes | yes | yes |
| Manage payment method domains | yes | yes | no | yes |
| Manage gateways and the default currency | yes | yes | no | no |
| Read raw gateway requests | yes | yes | no | no |
| Manage webhook endpoints | yes | yes | no | no |

Owner and admin are the same today. They part when team management arrives.

**Two views of one thing.** The customer and the merchant read a session differently. `View` is the customer's: what the page needs, plus the active attempt. `Get` is the merchant's: the session with its URL, its intent and the payer. An attempt has two shapes for the same reason. `CheckoutAttempt` is what the customer may see: status, next action, card details, failure code and what they typed. The merchant's `Attempt` adds the gateway, its reference, the gateway's own failure code and the authentication fields.

**Lists.** Every list pages by keyset on `(created_at, id)`, newest first, even short ones, so adding paging later never breaks a client. The query fetches one row more than the page and returns a cursor only when that row exists. There are no offsets, so a page never shifts when new payments arrive. A page is 25 rows by default and 100 at most. Events are the exception (6.4.3).

The code: `payments/payments.go`, `payments/interfaces.go`, `payments/caller.go`, `payments/access.go`, `identity/permissions.go`.

### 6.2 Gateway adapter

The contract every gateway implements is its own package, `khazina/internal/payments/gateway`. `adapter.go` holds the `Adapter` interface and what it is given; `step.go` holds the `Step` every call returns.

| Method | When | What it does |
|---|---|---|
| `Prepare` | the page asks for a method's form, before any attempt | returns what the page needs to mount the gateway's own fields |
| `Inspect` | the customer pressed Pay, before the attempt is inserted | checks the token and returns the card details the gateway knows so far |
| `Start` | right after the attempt is inserted | begins authentication |
| `Continue` | the customer came back, or someone asks again | reads the result from the gateway |
| `Capture` | the attempt is committed as `capturing` | the money call |
| `Status` | reconcile and the later re-checks | reads the capture back |
| `Capabilities` | the gateway service (6.10) | the card brands and currencies the merchant's account takes |

Rules of the contract:

- The contract has its own small types and never imports the database package. The core maps them to stored values in `payments/steps.go`. A gateway status cannot even be `canceled` or `expired`: those are never a gateway's call.
- Adapters never touch the database. They make their HTTP calls and return a step; the core applies it (6.3).
- `Prepare` returns a typed card form, one Go type per kind of form (`MPGSHostedSession` today), so a gateway can never hand the page a form it does not know.
- `Inspect` returns `ErrInvalidToken` when the gateway can already tell the token is unknown, used up, empty or another merchant's. A junk token then never costs one of the intent's 10 attempts. For MPGS that includes a session whose card has no security code: Retrieve Session shows `securityCode` masked (`xxx`) while the session holds one and leaves it out when the customer never entered it or a PAY already used it. Without this the payment would pass 3-D Secure and be refused at PAY ("A CSC value is required").
- `Continue` takes no input. After a challenge the adapter reads the result from the gateway itself, so nothing the browser posts is trusted.
- `Status` returns `ErrTransactionNotFound` when the gateway has no record, which the 10-minute rule needs (6.7).
- A step with status `capturing` means "ready to charge". An adapter never sends a money call from `Start` or `Continue`. Whichever of them returns it, the core runs the same capture: commit `capturing`, call `Capture`, apply the result.
- No database transaction is ever held open across a gateway call. A 30-second call would hold row locks for 30 seconds.
- `Capture` runs with `context.WithoutCancel`, so a customer closing the tab never aborts a PAY in flight.

`Step.Validate` refuses impossible steps before the core applies one: `requires_action` without a next action, `failed` without a failure, a next action with no kind or two kinds, a URL that is not absolute https, and any failure code, authentication method or authentication status outside the known lists.

A next action has three kinds, each named for what the page does, not for the gateway that asked:

- `form_post`: post these fields to this URL in a frame. The 3-D Secure challenge.
- `redirect`: open this URL. No v0.1 flow uses it.
- `device_check`: post these fields to this URL in a hidden frame and wait, at most 10 seconds. The 3-D Secure method step (6.8).

**Request logging.** Every adapter's HTTP client is wrapped in a recorder (`gateway/recorder.go`), so every gateway call is logged in one place. The recorder knows nothing about Postgres. It calls a `RequestLog` interface before sending and after, and `payments/requestlog.go` is the only code that writes `gateway_requests`. The core tags each call with its account, mode, gateway, intent and attempt, and a call without valid tags is refused before it is sent.

- The row is written before the request leaves, outside any transaction. A pod that dies mid-PAY still leaves "started, never finished" behind, and a rolled-back transaction cannot erase a call that really happened.
- The log fails open. If writing a row fails, the request is still sent and the failure goes to the application log. The log is for people and disputes; the attempt's state and the deterministic ids are what keep money safe.
- Each log write has its own 2-second limit, outside the call's own 30 seconds. A slow database adds at most 4 seconds to a call and never cuts one short.
- Header names are always stored. Values are stored only for an allowlist (`Content-Type`, `Content-Length`, `Date`, `Retry-After`, plus what the adapter adds); every other value reads `[redacted]`. It is an allowlist because the MPGS password travels in `Authorization`, and a new secret header from a future gateway must stay hidden until someone decides it is safe. Query values follow the same rule, and URLs are stored without user info.
- Bodies are stored as text, not JSON: a gateway in trouble may answer with an HTML error page, and that answer is the one worth keeping. With hosted fields they hold no card numbers. An adapter supplies its own body redaction, because only it knows which fields are sensitive. MPGS hides the per-session `aes256Key` in the Create Session answer.
- Redirects are never followed. A gateway API has no reason to redirect, and following a 307 would replay a money call to another host.
- A response is read up to 1 MiB. A bigger one is an error, with the first MiB kept.
- Text Postgres cannot store (a NUL byte, invalid UTF-8) is replaced before writing, so a strange answer still finishes its row.
- A request that fails before any connection exists returns `ErrNotSent`. Anything after a connection is ambiguous (6.7).

The code: `payments/gateway`, `payments/adapters.go` (a stored gateway turned into an adapter), `payments/requestlog.go`.

### 6.3 Transition

One unit of work is the only code that writes attempt, intent and session status: `inIntent` in `khazina/internal/payments/core.go`. HTTP handlers, River jobs and gateway notifications all reach it through the core. In one database transaction it:

1. reads the time from the database once;
2. locks the intent, then its session, then its attempts, always in that order, so two units of work can never deadlock;
3. runs the change, checking every attempt move against the table below (`moves.go`);
4. lets the intent and the session follow;
5. writes an event for each status that changed (6.4.3) and queues the jobs the change needs (6.11);
6. commits, and only then counts metrics and raises alerts, so a change that rolled back is never counted and never wakes anyone.

**How it stays safe when two things happen at once.** Postgres runs at its default isolation level, read committed. The row locks decide who goes first, and every path takes them in the same order, including canceling and expiring a session: they read the session's intent id first, which never changes, then lock the intent. A check made before the lock is only a fast refusal, never the decision. Behind the locks, the unique indexes of section 4 refuse a second active attempt or a second capture even if two transactions did race.

**Time comes from the database**, never from a server's clock, so every pod agrees on what has expired. A transaction reads it once, and Go works out every timestamp and cutoff from that value. A unit of work on an intent reads it after it holds the intent's lock, and as the wall clock (`clock_timestamp()`), not as `now()`, which Postgres freezes when the transaction begins ([Current Date/Time](https://www.postgresql.org/docs/current/functions-datetime.html#FUNCTIONS-DATETIME-CURRENT)). A transaction that began first and waited for the lock would otherwise stamp its work earlier than the work it waited for, and an attempt made later could sort before the one it replaced. Every `created_at` and `updated_at` such a unit writes is that one value, passed in; the column defaults remain only for rows made outside one. The same holds wherever a transaction takes a lock and then decides or stamps by the time: opening and changing a payment link, changing gateways and their routes, webhook endpoints and deliveries, sign-in codes, organizations and API keys all read the clock once they hold their lock, and every row they make or change in that transaction, a link's new checkout and a gateway's new routes included, carries that time.

**SQL stays plain.** Queries select, insert, update and delete with filters, joins, ordering, limits and `FOR UPDATE`. Every decision is Go code inside an explicit transaction, where it can be read and tested. Postgres keeps two jobs: the constraints in section 4, which only refuse, and the scope filter on merchants' reads. The exceptions are few and decide nothing: the attempt's `version = version + 1`, the Home summary's `count` and `sum` over 15-minute buckets, and the two values only the database knows (`NOW()` and the snapshot's `xmin`, 6.4.3). There are no triggers.

**No write can lose a column.** The update queries for attempts, intents and sessions set every column, so a half-filled parameter struct would silently clear the rest. Three things stop that:

- Only `core.go` builds those parameters. An attempt change starts from `changeOf(row)`, which copies every column of the locked row, and a move then changes the few it needs. A lint rule refuses the update types and queries anywhere else (`khazina/.golangci.yaml`).
- `locked.write` refuses a change built from another row or from an older version of the row.
- The query itself has `WHERE id = $id AND version = $version`, so even a stale change that got past Go updates nothing.

**What happens to a gateway answer** depends on where the attempt is. Each rule is tested against Postgres and the fake gateway (`core_test.go`):

- `Start` is claimed under the lock first (`started_at`). A second `Start` never reaches the gateway, so no gateway transaction id is ever sent twice.
- Every answer carries the attempt's `version` as it was when the call was made. A final answer (ready to charge, or failed) is a fact and applies to any attempt that is still open. A non-final answer (a challenge, still pending) is dropped if the attempt changed meanwhile, so an outdated challenge never replaces newer state.
- An answer that changes nothing writes nothing, so "still at the bank" never raises the version and never hides an answer another caller is bringing.
- An answer for an attempt past its `expires_at` ends it instead, as the table below says. An answer for an attempt that already ended changes nothing.
- Before capture, a failed `Start`, an invalid step, a move the table forbids, or a "ready to charge" step that does not say how the customer was authenticated fails the attempt with `processing_error`. No money can have moved.
- A `Continue` that gets no answer changes nothing. The attempt stays open, the caller gets `ErrGateway`, and the customer can retry or let it expire. Reading a result again is always safe.
- Only the caller whose write moved the attempt into `capturing` sends PAY. Everyone else finds it already `capturing` and only reads it.
- During capture, an answer that cannot be read, or any status other than `succeeded` or `failed`, leaves the attempt `capturing` for reconcile. Only `ErrNotSent` fails it at once.

Two answers should never come, and both are kept safe:

- If `Start` or `Continue` ever says `succeeded`, the gateway may really have charged. An open attempt moves to `capturing` whatever else is wrong with the answer, with `capture_sent_at` left empty, and alerts (`paid_before_capture`). Reconcile still asks the gateway, but the 10-minute rule never fails such an attempt: it stays `capturing`, the one-hour alert fires, and a person decides.
- An answer that says paid for an attempt we had already ended never changes it. It alerts (`capture_after_end`), so a person refunds the second payment.

The fake gateway (`gateway/gatewaytest`) counts every call it receives and records what each carried. So the money tests assert what really reached the gateway: a double click, two tabs or a late answer send `Capture` exactly once, and every call carries the intent's amount, currency and reference.

**Attempt moves:**

| From | To | When |
|---|---|---|
| `created` | `requires_action` | the bank needs a device check or a challenge |
| `created` | `processing` | the authentication result is not known yet |
| `created` | `capturing` | authenticated without a challenge, or a method with no authentication step |
| `requires_action` | `processing` | the customer came back and the result is not known yet |
| `requires_action` | `capturing` | the customer came back authenticated |
| `processing` | `requires_action` | the gateway asks the customer for another step, before they came back from a challenge |
| `processing` | `capturing` | authenticated |
| `created`, `requires_action`, `processing` | `failed` | declined or errored before capture, or left `created` for two minutes (5.6) |
| `processing` | `failed` | `expires_at` passed: the bank never answered, `authentication_unavailable` |
| `created`, `requires_action` | `expired` | `expires_at` passed |
| `created`, `requires_action`, `processing` | `expired` | its session expired |
| `created`, `requires_action`, `processing` | `canceled` | the customer or the merchant |
| `capturing` | `succeeded` | approved |
| `capturing` | `failed` | a definite decline, a capture that never left, or no clear answer from the gateway 10 minutes after `capturing_at` (6.7) |

An attempt may also stay in an open status while its details change: a device check becomes a challenge inside `requires_action`. `succeeded`, `failed`, `expired` and `canceled` are final. `capturing` is never canceled or expired; only the gateway's answer ends it.

**Back from the bank with no answer.** Sometimes the bank sends the customer back and MPGS still says `AUTHENTICATION_PENDING`, for good: two results of the sandbox's simulator do this, and were still pending when we stopped asking. So the return itself moves the attempt to `processing`, clears `next_action` and brings `expires_at` forward to 20 seconds from now, before the gateway is asked.

- `expires_at` only ever moves closer, and only the first return moves it. Returning again, polls, notifications and sweeps never extend it.
- Only the return starts this wait. A customer who never came back may still be reading an SMS, so nothing changes for them.
- During the wait, a challenge that is still pending keeps the attempt in `processing`, so the customer is never sent back to the bank for it.
- An answer inside the wait counts as always. When the wait is over the attempt is `failed` with `authentication_unavailable`, and no later answer can charge it. It still counts as one of the payment's 10 tries.
- So the merchant gets `payment_intent.payment_failed` for it, and the attempt's `expire_time` in the API can move earlier once, when the customer returns. It never moves later.
- The page's own reads end it on time, and a read that hangs is given up when the wait is over. With the page closed, a job reads once more after 10 seconds and the minute sweep ends it. That job is the return's own (`after_return`), so a check that was already queued or running never takes its place.
- 20 seconds comes from the sandbox: in 75 returns with a real result, the first read already had it, in 0.9 seconds at the slowest. That leaves room for a slow bank and four more reads.
- Nothing in the return says whether the bank finished or refused to show its page a second time. After a reload during the challenge, a bank that refuses the second open therefore starts the 20 seconds too, and a customer who approves in the bank's app later than that is not charged and has to pay again. Waiting longer would bring back the wait with no end.

**The intent follows its attempts**, in the same transaction, as Stripe's does ([PaymentIntent lifecycle](https://docs.stripe.com/payments/paymentintents/lifecycle)): "If the payment attempt fails (for example, due to a decline), the PaymentIntent's status returns to `requires_payment_method` so that the payment can be retried."

| Attempts | Intent |
|---|---|
| one `succeeded` | `succeeded`, with `succeeded_at`; its session becomes `complete` |
| one is `requires_action` | `requires_action` |
| one is `created`, `processing` or `capturing` | `processing` |
| none, or the last one failed, expired or was canceled | `requires_payment_method` |

`succeeded` and `canceled` are final and never follow anything. The intent's status is stored because the payments list filters on it.

**How an intent and a session end:**

| What | Ends as | When |
|---|---|---|
| intent | `canceled`, reason `merchant_canceled` | the merchant canceled it or its session; refused while an attempt is capturing or after one succeeded. Open attempts are canceled with it. |
| intent | `canceled`, reason `expired` | its session expired unpaid |
| session | `complete` | its intent succeeded |
| session | `expired` | `expires_at` passed; skipped while an attempt is capturing |
| session | `canceled` | the merchant canceled it |

The code: `payments/core.go`, `payments/moves.go`, `payments/steps.go`, `payments/attempts.go`, `payments/endings.go`.

### 6.3.1 Failure codes

Our own stable codes, part of the public API: few, snake_case, only ever added, never renamed. They are Go constants in `gateway/step.go`, stored as text.

| Code | Meaning |
|---|---|
| `card_declined` | The bank declined, with no more specific reason. |
| `insufficient_funds` | Not enough money on the card. |
| `expired_card` | The card has expired. |
| `incorrect_cvc` | Wrong security code. |
| `authentication_failed` | The customer failed or did not complete 3-D Secure. |
| `authentication_unavailable` | 3-D Secure could not run for this card, or the bank never gave its answer. |
| `blocked` | Blocked by risk or fraud rules. |
| `customer_aborted` | The customer aborted at the bank or gateway. |
| `card_not_supported` | The card type or method is not enabled for this merchant. |
| `retry_limit_exceeded` | Too many tries with this card. |
| `processing_error` | Something failed on our side or the gateway's, and nothing was charged. |

The gateway's own code (for MPGS, `response.gatewayCode`) is stored beside ours in `gateway_failure_code`. "Why was this declined" can then still be answered when the request log has a gap. It is shown in the dashboard and is not part of the stable API.

### 6.4 Public API

The protos in `proto/` are the single source for the server, the TypeScript clients, the OpenAPI file and the docs. The API is split by who calls it, and each part accepts only its own credential:

| Package | Called by | Credential | Holds |
|---|---|---|---|
| `fidraq.payments.v1` | merchants' servers; the dashboard | a secret API key; the dashboard's session cookie | payment intents, checkout sessions, payment links, payment method domains, payment settings, events |
| `fidraq.checkout.v1` | the payment element, from the checkout's own origin | the session's client secret | the checkout view, preparing a method, attempts |
| `fidraq.gateway.v1` | the gateway itself | the gateway's own secret (6.8.1) | receiving a notification |
| `fidraq.dashboard.*` | the dashboard only | the session cookie | sign-in, the workspace, gateways, the gateway request log, API keys, webhook endpoints, the Home summary. Private: it may change at any time. |

The dashboard uses the same `fidraq.payments.v1` handlers that merchants' servers do, so the two can never drift apart. The few request fields a key never needs to send (`account_id` and `environment`, which the key fills in, and the dashboard's `needs_attention` filter of `ListPaymentIntents`) are marked `google.api.field_visibility` `DASHBOARD`, which keeps them out of the OpenAPI file and the reference.

What is shaped by a gateway or by a dashboard screen stays out of the public API, because the public API is frozen and those are not. The gateway request log is the gateway's own wire format, so it is read through `fidraq.dashboard.gateway.v1.GatewayRequestService`, and the public API has no address for it: only the dashboard's own API serves it, behind a sign-in. `needs_attention` means "what Home counts", with time windows that may change, so a key that turns it on is told the field does not exist (`FIELD_UNKNOWN`). A test lists every field marked `DASHBOARD`, so a new one cannot be added without deciding what a key gets.

**REST for merchants, one set of handlers.** The payments API is served as REST (`POST /v1/checkoutSessions`, `GET /v1/paymentIntents/pi_...`), and `API_URL` serves nothing else: a ConnectRPC, gRPC or gRPC-Web call there is a 404, like any unknown path. One protocol on the public host is one thing to document, test and keep stable. Every RPC carries a `google.api.http` annotation, and [Vanguard](https://github.com/connectrpc/vanguard-go) serves REST from them on a `connect.Server`, so REST passes the same key check, rate limits, validation and error mapping as the dashboard's calls; there is no second code path and no hand-written REST handler. The dashboard calls the same handlers over ConnectRPC, under `/api` on its own host. A test fails if a public method has no route, and another proves the API host refuses every Connect protocol while the dashboard still answers. The handlers use connect-go v2 on one chi router and one HTTP server.

**Each host serves only its own side** (`khazina/server/router.go`):

| Setting | Example | Serves |
|---|---|---|
| `API_URL` | `api.fidraq.com` | `fidraq.payments.v1` for API keys, and the gateway notification address |
| `CHECKOUT_URL` | `checkout.fidraq.com` | the checkout pages, fidraq.js and `fidraq.checkout.v1` |
| `DASHBOARD_URL` | `dashboard.fidraq.com` | the dashboard; khazina serves `fidraq.dashboard.*` and `fidraq.payments.v1` under `/api` there, so the session cookie stays first-party |

A request for another side's path, or for any other host, is 404. A checkout page can then never be scripted into calling a merchant endpoint on its own origin. When all three settings name one host, as in development, that host serves everything. `/health` answers on any host. When all three are https, every answer carries `Strict-Transport-Security`.

**Credentials.**

- A secret API key goes in `Authorization: Bearer sk_test_...`. It may also be the username of HTTP basic auth with an empty password, as in Stripe's `curl -u sk_test_...:`. Nothing else is accepted that way. The payments API on `API_URL` takes only keys and answers `API_KEY_REQUIRED` to anything else (6.4.2).
- A session's client secret, `cs_..._secret_...`, goes in `Authorization: Bearer` on the checkout API (5.10).
- The dashboard signs in with an emailed 6-digit code and then holds an opaque `__Host-fidraq_session` cookie. Only its SHA-256 is stored. A session ends after 7 days unused or 30 days at most. There are no passwords, JWTs or refresh tokens. The code is tied to the browser that asked for it by a second cookie, lives 10 minutes and allows 5 tries. An address gets at most 10 sign-in emails an hour, and a network at most 30 wrong codes an hour. Known and unknown addresses get the same answer. The details are in `khazina/internal/identity/auth.go`.
- Each API's interceptor only checks that the credential is real and builds the caller. Whether that caller may touch a row is decided in payments (6.1).
- Prefixes say what a token is, which also lets secret scanners catch a leaked key ([GitHub](https://github.blog/engineering/platform-security/behind-githubs-new-authentication-token-formats/)). Credentials never go in request messages.

**Browsers.** The payment element calls the checkout API on its own origin, so Fidraq sends no CORS headers there and browsers block every other site's scripts. The payments API on `API_URL` answers CORS for any origin: it takes a bearer key, never a cookie, so another website gains nothing by calling it. The dashboard's interceptor refuses any request whose `Origin` is present and is not the dashboard's (`DASHBOARD_ONLY`), on top of `SameSite=Strict`.

**Ids.** A public id is a prefix plus the UUID in base62, 22 characters: `pi_7n42DGM5Tflk9n8mt7Fhc7`. The database stores plain UUIDs; encoding happens only at the edges (`internal/pkg/publicid`).

| Prefix | What | Prefix | What |
|---|---|---|---|
| `pi_` | payment intent | `evt_` | event |
| `cs_` | checkout session | `we_` | webhook endpoint |
| `plink_` | payment link | `key_` | API key |
| `att_` | attempt | `gw_` | gateway |
| `pmd_` | payment method domain | `greq_` | gateway request |
| `acct_` | account | `org_` | organization |

Session and attempt ids appear in URLs, so they must stay random (UUID version 4) and never become time-ordered. Error messages name rows by their public ids, so a message can be pasted into a support request and searched.

**REST JSON.** Answers use lowerCamel names (requests accept snake_case too), leave out fields without a value, and write enums as names (`SUCCEEDED`) and durations as `"3600s"`. An unknown field or query parameter is refused with `FIELD_UNKNOWN`, never dropped, so a typo such as `metdata` fails loudly instead of losing the metadata. The checkout and dashboard APIs ignore unknown fields instead: their only callers ship with khazina, and during a rolling deploy a newer page may briefly talk to an older server. A custom method such as `:cancel` takes an empty body. Bodies are capped at 64 KiB. Every miss on the API host answers the JSON error body (6.9), never plain text or a redirect: `/`, an unknown path, a path with a doubled slash and another side's path are `NOT_FOUND`, and a known path with the wrong method is 405 with `Allow`, all in the caller's language. An error Vanguard raises before any handler runs, such as a body packed in a way it cannot read, gets a reason and a localized message in the same place. The gateway's notification address is served the same way, so it answers the same body, without the key challenge. When one host serves every side, as in development, a miss under the dashboard's `/api` keeps ConnectRPC's plain answer. A crash in a handler answers the same body with `INTERNAL`, and every 401 of the payments API carries `WWW-Authenticate: Bearer realm="Fidraq API"`, which [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110.html#section-15.5.2) requires of a 401.

**Money** is a decimal string plus a currency, in whole units of the currency and never in its smallest unit: `"150.00"`, `"SAR"`. A create must write every minor digit of its currency. `"1500"` in SAR is refused with `AMOUNT_NEEDS_MINOR_DIGITS`, and the message shows `"1500.00"`; `"15.000"` in BHD passes. Stripe takes integers in the smallest unit, so a developer who brings `1500` for 15 riyals would otherwise charge 1,500 of them, and the missing digits are the one sign that tells the two meanings apart. A currency without minor digits, like JPY, has no such sign and takes `"1500"`. The amount filter of a list still reads `"15"`, since a filter charges nobody. Answers always show the full minor digits (`"12.500"` for BHD, `"1500"` for JPY). In Go it is always `money.MinorAmount` and `money.Currency` (5.14).

**Paging.** Lists take `page_size` and `page_token` and return `next_page_token`, empty on the last page ([AIP-158](https://google.aip.dev/158)). The token is the keyset cursor, base64url-encoded; clients treat it as opaque.

**Idempotency keys.** Only creates use one.

- It comes two ways. The request field `idempotency_key` is a version 4 UUID, matched in any letter case. Or the `Idempotency-Key` header, as Stripe has it: 1 to 255 printable ASCII characters with no space at either end, sent once, used as sent, so `order-1001` works. A bad header is `IDEMPOTENCY_HEADER_INVALID`. If both come and differ, the request is `IDEMPOTENCY_KEYS_DIFFER`, never one silently winning.
- On every other call the header is ignored, because Stripe's SDKs send it on every POST.
- Creating a checkout session or a payment link takes an optional key, kept in `idempotency_keys` for 24 hours, as Stripe keeps keys ([Idempotent requests](https://docs.stripe.com/api/idempotent_requests)). Within that time the same key with the same request returns what the first call made. After it the key is free again, so a shop that uses order ids as keys can make a new session for the same order the next day.
- A key reused with a different request, or for the other operation, is `IDEMPOTENCY_KEY_REUSED` (409).
- The create and its key row commit in one transaction. Two requests racing with one key both get the same object: the second insert hits the primary key and reads the first.
- Only successes are stored, so a refused request can be fixed and resent with the same key. Stripe also stores the first failure; Fidraq does not, on purpose.
- The fingerprint of a request uses fixed JSON names and leaves out empty fields, so a release may add a field without breaking a key made before the deploy. A pinned test fails if the encoding of today's fields changes.
- An attempt needs a key and keeps it on its own row. Its fingerprint covers what decides it (method, card token, take-over target, customer details) and leaves out the browser details and the payer's IP, which a retry from a reconnected phone may change.

**Metadata.** Up to 20 string pairs of the merchant's own, with keys of 1 to 40 characters and values of up to 500, one line each, set when a session or link is created. They live on the payment intent: a session writes its metadata to its intent, and a link copies its metadata onto every intent it makes. Webhooks and lookups then find them in one place.

**OpenAPI and docs.** `mise run gen` writes `docs/openapi/payments-v1.yaml` (OpenAPI 3.1) from the annotations and the proto comments, REST routes only, and `check:gen` fails when it is stale. Nothing in it is written by hand: summaries, examples and the `Idempotency-Key` header come from options on the protos. The `account_id` and `environment` fields the dashboard sends are left out of the public file, because a key already says which account and mode it works in. The docs site in `docs/site` (Astro Starlight, Arabic and English) builds its API reference from that file, so the reference cannot drift from the API. The table of HTTP statuses is one file, `docs/http-statuses.json`, and a test fails when khazina can send a code it does not list.

**Breaking changes.** `mise run lint:breaking` compares the protos with the `v0.1.0` tag (`buf breaking`, with the dashboard and checkout packages ignored, since their only callers ship with khazina) and fails if a REST route of `v0.1.0` is gone. Until that tag exists it only says so: the API is not frozen before the release.

The code: `proto/`, `khazina/internal/transport` (6.6), `khazina/server/router.go`.

### 6.4.1 API style

The protos follow Google's API Improvement Proposals ([AIPs](https://google.aip.dev)) unless this section says otherwise. `mise run lint:proto` runs `buf lint` and Google's [API linter](https://linter.aip.dev) on every proto.

- Get, Create, Update and custom methods such as `:cancel` return the resource itself. List returns a `List...Response` with `next_page_token`. Delete returns `google.protobuf.Empty` ([AIP-131](https://google.aip.dev/131) to [136](https://google.aip.dev/136)).
- Every field says how it behaves with `google.api.field_behavior` ([AIP-203](https://google.aip.dev/203)). Every message, field, enum value and method has a doc comment; they are the API docs.
- Life cycles are `State` enums in a `state` field. Times are `*_time` timestamps, currencies `currency_code`, lifetimes `ttl` durations ([AIP-216](https://google.aip.dev/216), [142](https://google.aip.dev/142), [143](https://google.aip.dev/143)).
- URIs are camelCase collections: `/v1/paymentIntents/{payment_intent_id}`, `/dashboard/v1/gateways/{gateway_id}:activate`.
- Update takes the resource and an `update_mask` ([AIP-134](https://google.aip.dev/134)). Only the named fields change, so `active: false` can be sent. A path that cannot change is `UPDATE_MASK_INVALID`.
- Input rules live in the proto as protovalidate rules, so an error's field path always comes from the generated descriptors. Rules that need the database or the money package stay in the services, written once.
- Errors follow [AIP-193](https://google.aip.dev/193) (6.9).

**How the JSON reads.** One rule for every name and value on the wire, so nobody has to guess a spelling:

1. Keys are the proto field in lowerCamelCase. Requests also accept the snake_case name and an enum's number, because protojson does, but the docs show neither and neither is promised.
2. A life cycle is a field named `state`, never `status` ([AIP-216](https://google.aip.dev/216)).
3. A time is a `Timestamp` named `*_time`, sent as RFC 3339 in UTC ([AIP-142](https://google.aip.dev/142)). Never Unix seconds, never `*At`.
4. Money is `amount`, a decimal string, with `currency_code` ([AIP-143](https://google.aip.dev/143)).
5. An enum is for a closed set Fidraq owns. Its values are `UPPER_SNAKE_CASE` and never repeat the enum's name: `"state": "OPEN"`, `"uiMode": "HOSTED_PAGE"`, `"environment": "TEST"`. The zero value alone is `X_UNSPECIFIED`, and it is never returned. Every public enum's comment says it may gain values, so a client must not fail on one it does not know.
6. Lowercase snake strings are for open sets and for values that come from the gateway or the card networks: an event's `type`, `failure_code`, a card's `brand`, `local_brand` and `funding`. Several are Stripe's spellings on purpose (`payment_intent.succeeded`, `card_declined`, `visa`).
7. Error reasons are `UPPER_SNAKE_CASE` (AIP-193).
8. A missing field is its zero value: `false`, `""`, an empty list, no object. A list with nothing in it is absent, not `[]`. This can never be switched, because printing zero values would start sending `"clientSecret": ""` and break every truthiness check. Where false must be told apart from unset, the field is `optional`: `PaymentLink.active` and `PaymentMethodDomain.enabled` always print.
9. One fact has one name everywhere. The person paying is `customer_details` on a payment intent, a checkout session and an attempt, and the list filter is `customer_email`; `customer` stays free for a saved customer's id. fidraq.js uses the API's names and values for the same facts (`state`, `expireTime`, `currencyCode`, `environment`). Its `CheckoutSession` is the customer's view, flatter and smaller than the API's, and `element.js` builds it field by field from the checkout API, which may change with any release, so nothing reaches merchants' pages by accident. fidraq.js's own words stay lowercase: the page's `status` and its error codes.

A test fails if an enum value in any package repeats its enum's name.

Where Fidraq looks like Stripe instead, on purpose:

- **Ids, not resource names.** Resources are named by prefixed ids (`pi_...`), not AIP-122 names such as `accounts/a1/paymentIntents/p1`. Ids are what merchants know from Stripe, they fit in URLs and support requests, and the prefix says what an id is. So requests carry `payment_intent_id` where AIP has `name`.
- **Account and mode, not a parent.** A collection belongs to an account and a mode, sent as `account_id` and `environment`, not as an AIP-132 `parent`. A key fills both in (6.4.2).
- **Flat creates.** Create takes the resource's fields flat in the request, as Stripe does, not a resource message plus an id.
- **`idempotency_key`, not `request_id`.** [AIP-155](https://google.aip.dev/155) asks for a field, which puts it in generated clients and docs; the name is Stripe's because payment developers know it.
- **Typed list filters, not a filter string.** `ListPaymentIntents` takes `states`, `external_id`, `customer_email`, `amount` with `currency_code`, and for the dashboard `needs_attention`; `ListCheckoutSessions` takes `payment_link_id` and `payment_intent_id`. Typed filters are checked by protovalidate, show up in the generated docs, and need no [AIP-160](https://google.aip.dev/160) filter grammar on the server.
- **`ListEvents` continues after an event id**, not a page token (6.4.3).
- **Singletons take account and mode.** `PaymentSettings` and the dashboard's `ActivitySummary` are [AIP-156](https://google.aip.dev/156) singletons, one per account and mode, read with Get and addressed by `account_id` and `environment` instead of a `name`.
- **Enum values without the enum's name.** [AIP-126](https://google.aip.dev/126) says the values of an enum nested in a message should not carry its name, and AIP-216 says the same of every `State`; AIP-126 asks a package-level enum to keep the prefix. Fidraq drops it everywhere, `Environment` included (`TEST`, `LIVE`), so the JSON has one rule and no exception. `buf lint` runs with `ENUM_VALUE_PREFIX` off for that reason alone; `ENUM_ZERO_VALUE_SUFFIX` stays on. The price: the values of every enum nested in one message share that message's namespace, so protoc refuses the same name twice. `PaymentIntent.State` can never gain `EXPIRED` while `CancellationReason` has it. **Before adding a value, check the other enums in the same message**, and the package-level enums of the same package among themselves.
- **`CANCELED`, with one L.** AIP-216's list of states has `CANCELLED`, and Google's linter asks for it (`core::0216::value-synonyms`, turned off). Fidraq keeps `CANCELED`, like `payment_intent.canceled`, `cancel_time` and Stripe; two spellings of one word in one API would be worse than either.
- **The error body is the HTTP one.** AIP-193 describes the JSON error as `{"error": {"code", "status", "message", "details"}}`, and that is what the API host sends (6.9). Vanguard's own REST error is the bare `google.rpc.Status`, so one codec in `transport/rpc` wraps it, and the same writer answers every miss.

`proto/api-linter.yaml` turns off only the linter rules that would demand those things, and says why. A single exception is turned off next to its field or method, with the reason.

The protos carry no language options. `proto/buf.gen.yaml` sets the Go import path at generation time. The generated Go lives inside the server, in `khazina/internal/transport/proto`, where a lint rule keeps business code from importing it. The TypeScript is generated into `packages/proto` for the dashboard, the dev scripts and the e2e tests. Generation runs offline with pinned plugins.

### 6.4.2 API keys

Keys live in identity, because a key is who the caller is: `khazina/internal/identity/apikeys.go`. The payments API checks them in `transport/paymentsapi/keys.go`.

- **Shape.** `sk_test_` or `sk_live_`, then 43 random base62 characters (32 bytes from `crypto/rand`), then a 6-character checksum of everything before it. The checksum lets the server refuse a mistyped or cut-off key without touching the database. It is public and proves nothing, so it is never a security check. The key's mode is read from its row, never from its prefix.
- **Storage.** Only a SHA-256 hash of the secret is stored, under a unique index, plus the last 4 characters to tell keys apart. A plain hash is enough because the secret has 256 bits of randomness; there is nothing to guess. The secret is returned once, when the key is created, and never again. That is why creating a key takes no idempotency key: a retry could not return the secret.
- **Test and live.** A key belongs to one account and one mode. A request may leave out `account_id` and `environment` and the key fills them in. A request that names another account (`API_KEY_ACCOUNT_MISMATCH`) or the other mode (`API_KEY_TEST_ONLY`, `API_KEY_LIVE_ONLY`) is refused rather than silently corrected. An object of the other mode, read by id, is `NOT_FOUND`, exactly as for a stranger.
- **What a key reaches.** Payment intents, checkout sessions, payment links, payment method domains, events, and reading payment settings. It never changes the default currency (`DASHBOARD_ONLY`), and it never reaches gateways, raw gateway requests, webhook endpoints or anything else in the dashboard API, which takes a sign-in and never a key. There are no restricted keys in v0.1.
- **Who manages keys.** Owners and admins create, list and revoke keys in the dashboard; members cannot see them. A key keeps working after the person who made it leaves, as with Stripe: it belongs to the business. An account has at most 20 active keys per mode, counted under a lock on the account row.
- **Revoking** takes effect on the next call; nothing caches a key. There is no rolling in v0.1: create a new key, deploy it, then revoke the old one.
- **Limits.** Each key may make `API_KEY_CALLS_PER_MINUTE` calls (default 1,500). Each address (an IPv4 address or an IPv6 /64) may send `API_KEY_FAILURES_PER_MINUTE` unknown or revoked keys (default 20); after that its bad keys get `RATE_LIMITED`. The failure limit is checked only when a key fails, so a valid key keeps working from an address that also sends bad ones. The counters are the in-memory limiters of 5.11.
- **Last used** is shown to the minute and written at most once a minute per key. A failure to write it is logged and never fails the call.
- **Logs** carry the key's id (`key_...`), never its secret.

**The publishable key** is what fidraq.js takes in the merchant's page: `khazina/internal/identity/publishablekey.go`. Stripe's does the same job: it "identifies your Stripe account in client-side code", is made automatically, is shown by default and cannot be expired ([Stripe's keys page](https://docs.stripe.com/keys)).

- **Shape.** `pk_test_` or `pk_live_`, then the 22 base62 characters of the account's id (what follows `acct_`), then a 6-character checksum: 36 characters, for example `pk_test_3Nek6Og6M3QlxPbL3wAvEJ2MIHCO` for `acct_3Nek6Og6M3QlxPbL3wAvEJ`. It matches `^pk_(test|live)_[0-9A-Za-z]{28}$`.
- **Derived, never stored.** The key is worked out from the account id and the mode, so there is no table, no lookup on a checkout call, nothing to create with an account and nothing to backfill. Decoding gives the account and the mode back.
- **No secret in it.** The account id is on every resource and the checksum is public arithmetic, so anyone who knows an account id can write its key. That is fine: the key grants nothing by itself. A checkout call needs the session's client secret first, and the key is checked only after the secret.
- **The alphabet** is the ids' own base62 (`0-9A-Za-z`): no punctuation, so a double click selects the whole key, and the body is the account id a merchant already sees elsewhere. Look-alike characters are not removed, because keys are copied, not typed, and the checksum catches a wrong character.
- **The checksum** is the secret key's: CRC-32 of everything before it, prefix included, written as 6 base62 characters (62^6 is more than 2^32, so every value fits). The tests change every single character of a key to every other character and swap every pair of neighbours, and each one is refused. Because the prefix is under the checksum, a test key edited by hand into a live one is refused as invalid; the live key has to be copied from the dashboard. A body that is not a 128-bit id is refused too, so every account has exactly one key per mode.
- **What it may do.** Open a checkout for a session of its own account and mode, together with that session's client secret (5.10). Nothing else. On the payments API it is refused before any lookup with `PUBLISHABLE_KEY_NOT_ALLOWED` ("This is a publishable key. It only works in fidraq.js. Use your secret key here."), since pasting it there is the likely mistake.
- **How it travels.** fidraq.js hands it to the frame in the same message as the client secret, and the frame sends it on every checkout call in the `Fidraq-Publishable-Key` header. The checkout API is not part of the frozen surface, so the header can change together with fidraq.js. What merchants depend on is `Fidraq(key, options)` and the two prefixes.
- **The dashboard** shows it above the secret keys with a copy button, to owners and admins, from `GET /dashboard/v1/publishableKey`. The dashboard never builds the key itself.
- **No rotation.** There is nothing to leak. If a key ever has to be retired, stored keys with a different body can be accepted beside derived ones: a server change, with no change to fidraq.js or to merchants' pages.

### 6.4.3 Events and webhooks

**Events.** The unit of work (6.3) writes an event in the same transaction as the change it describes, so an event exists exactly when its change does. It compares the intent's and the session's status before and after its work, so no code path can change a status without its event.

| Type | When |
|---|---|
| `payment_intent.succeeded` | the payment was paid |
| `payment_intent.payment_failed` | an attempt failed, including one whose bank check got no answer in time (6.3); one per failed attempt, and the customer can try again |
| `payment_intent.canceled` | the payment will never be paid |
| `checkout_session.completed` | the session's payment was paid |
| `checkout_session.expired` | the session ran out unpaid |
| `checkout_session.canceled` | the merchant canceled the session |

Each event row holds the whole event as the API's JSON: its id, type, account, mode, time, and a copy of the payment intent or checkout session as it was at that moment. A late delivery or a catch-up read shows what happened then, not newer state. The copy of a session leaves out its `client_secret`, because merchants log webhook bodies. Only things the merchant may see become events; gateway calls, retries and alerts never do. Events are kept 30 days and then deleted by an hourly job.

**Catch-up.** `EventService` has `GetEvent` and `ListEvents`, readable with an API key. `ListEvents` returns events oldest first after `after_event_id`, the last event the shop handled. A server that was down longer than webhooks retry stores one id and continues from it.

The place to continue from has to be safe when transactions commit in a different order than they start. An event written early by a transaction that commits late would land behind the shop's saved place and never be seen. So each event records the transaction that wrote it and a sequence number, and `ListEvents`:

- orders by the pair and continues after the saved event's pair;
- returns only events whose transaction is older than the oldest transaction still running (the reader's snapshot `xmin`).

Every transaction older than that has finished, so nothing can appear behind a saved place. An event may show a little later while an older transaction is open, never out of order and never skipped. A test opens two transactions that commit in the other order and checks this. The price: `xmin` covers the whole database, so any long write transaction, in any area, holds catch-up back until it ends. An `after_event_id` older than 30 days, or not in this account and mode, is `EVENT_TOO_OLD`.

**Endpoints.** Owners and admins add up to 16 endpoints per account and mode, each with an https URL, a description and the event types it gets.

- The address must be on the public internet. Private, loopback, link-local and reserved IPs, `localhost`, `.local`, `.internal` and single-label names are refused when saved. Every connection is checked again after DNS (`internal/pkg/publichttp`), so a name that later resolves to an internal machine is refused too.
- Redirects are not followed, because a redirect could point at an address the check never saw.
- The signing secret is a [Standard Webhooks](https://www.standardwebhooks.com) secret: `whsec_` plus 32 random bytes in base64. It is encrypted like gateway passwords and bound to the endpoint's id. Owners and admins can show it again. It has no test or live prefix, because the Standard Webhooks libraries strip `whsec_` and decode the rest.

**Delivery.** Writing an event also creates one delivery row per enabled endpoint that listens to its type and queues a job, all in the same transaction.

- The job signs the body the Standard Webhooks way: `webhook-id` (the event id), `webhook-timestamp`, and `webhook-signature: v1,<HMAC-SHA256 of id.timestamp.body>`. The signing is tested against the spec's own published example. Any of the official libraries can verify it.
- The POST has a 15-second limit. Any 2xx counts.
- Otherwise the delivery keeps the status and the first 1 KiB of the answer, or a short failure code (`timeout`, `dns`, `tls`, `refused`, `not_public`, `not_https`, `connection`). It never keeps the raw error, which could reveal internal addresses.
- The next tries come 1 minute, 5 minutes, 30 minutes, 2, 6, 18 and 46 hours after each failure: 8 tries over about 73 hours.
- Receivers skip duplicates by `webhook-id`, which a resend keeps.
- A resend from the dashboard starts a new generation of the delivery under a row lock. A job from an older generation finds it is stale and neither sends nor records, so a resend never runs beside retries already scheduled.

**A failing endpoint.** The first failure marks the endpoint failing; a success clears it. After three days of failures the endpoint is turned off in the same transaction as that failure, its waiting deliveries end as failed, and an email to the account's owners and admins, in Arabic and English, is queued with it, so a crash cannot lose the email. The last retry comes after the three-day mark, so an endpoint with a single failing event still reaches it. Turning an endpoint off by hand ends its waiting deliveries the same way; turning it back on starts it afresh, with new events only. A delivery that never arrived is not lost: the event stays readable through `ListEvents` for 30 days.

The code: `payments/events.go`, `payments/eventlist.go`, `payments/webhookendpoints.go`, `khazina/internal/webhooks`, `internal/pkg/webhooksign`.

### 6.5 Boundaries

Fidraq is a modular monolith: one binary, made of areas. Payments is the core area. Identity (users, organizations, accounts, sign-in, API keys) is generic. Billing arrives later as its own area.

Inside payments:

- Transports call in: the Connect handlers, the checkout pages, River jobs and gateway notifications. They map their world (proto, HTTP forms) to Go types and call a service.
- The services use plain Go types. They never import protobuf or connect.
- The core is the unit of work, the money rules and the adapter contract.
- Going out are the gateway adapters and Postgres through sqlc. Payments uses sqlc directly rather than a repository layer, because some money rules live in Postgres on purpose (section 4).

Rules between areas, each enforced by a lint rule on imports (`khazina/.golangci.yaml`):

1. An area calls another only through its Go API, never its tables. Each owns a Postgres schema and a store package. Payments uses identity's accounts and scopes through a small interface it declares itself, and cannot import `identity/store`.
2. Dependencies point one way. Identity cannot import payments. Business code cannot import transport.
3. Gateway code (`payments/gateway`, `payments/mpgs`) cannot import payments or its store. An adapter cannot call the unit of work or read a session; the compiler refuses it. `payments → gateway ← mpgs`.
4. A client (`internal/clients/mpgs`) speaks one outside API and imports neither payments nor identity.
5. The fake gateway is importable only from tests.

Payments tells other areas what happened through events (6.4.3). Billing, when it comes, calls payments and reacts to its events; payments never calls billing.

### 6.6 Code structure

```
khazina/
  server/             the composition root: everything is built once here and handed out
  internal/
    payments/         the payments area
      core.go           the locked unit of work that writes every status
      moves.go          the attempt move table and how the intent follows
      steps.go          a gateway step mapped onto the attempt's columns
      attempts.go       insert, take over, start, continue, capture, reconcile
      endings.go        cancel, expire, fail stuck attempts
      events.go         events and webhook deliveries, written inside the unit of work
      jobs.go           River workers and sweeps
      access.go         who may load a row
      intents.go, sessions.go, links.go, domains.go, settings.go, gateways.go, ...   the doors
      adapters.go       a stored gateway turned into an adapter
      requestlog.go     the only code writing gateway_requests
      store/            the payments schema: migrations, queries, generated sqlc
      gateway/          the contract adapters implement, and the recorder
        gatewaytest/    the fake gateway, for tests only
      mpgs/             the MPGS adapter (6.7, 6.8)
    identity/         users, organizations, accounts, sign-in, API keys, permissions; its own store/
    webhooks/         sending and retrying outgoing webhooks
    alerts/           raising alerts and delivering them (6.9)
    telemetry/        the OpenTelemetry setup (6.12)
    database/         the pool and the migration runner (section 9)
    clients/mpgs/     a plain MPGS client: typed requests and answers, nothing about payments
    clients/email/    SMTP and the email templates
    i18n/             the Arabic and English messages for every error reason
    pkg/              small shared packages: money, publicid, reason, crypto, publichttp, webhooksign
    transport/        one folder per audience, with no business logic
      paymentsapi/      fidraq.payments.v1, for keys and for the dashboard
      checkout/         fidraq.checkout.v1 and the hosted pages (5.12)
      dashboard/        fidraq.dashboard.* and its cookies
      gatewayapi/       the gateway notification address
      apierr/           service errors to API errors (6.9)
      rpc/              shared plumbing: mounting, REST, tokens, page tokens, update masks
      ratelimit/        the in-memory limiter (5.11)
      middleware/       client IP, language, request logging
      proto/            Go generated from the protos; never edited by hand
```

- Each gateway is two layers. The client speaks the provider's API and knows nothing of attempts or steps. The adapter uses the client and holds every money decision.
- Every door goes through the same core, so transactions and status writes exist in one place only.
- `payments.New` returns concrete types, and every caller holds only the interface it needs. Dependency injection is by hand, in `server/dependencies.go`, without a framework.
- Tests pass `WithResolver` to hand every gateway the fake adapter, so the API tests run the whole server against it.

### 6.7 MPGS capture mapping

How the MPGS adapter turns a PAY answer into a step. The code is `khazina/internal/payments/mpgs/capture.go`. Values come from the official [Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html) docs and were run against the Credimax sandbox.

**Before trusting an answer**, the adapter checks that it matches the request: order id, transaction id `capture`, type `PAYMENT`, amount and currency. A mismatch is treated as unknown and alerts (`gateway_mismatch`). Amounts in MPGS answers are decimals whose spelling varies (`1.000` in one answer, `1.0` in another), so they are compared in minor units, never as text. Card details in an answer are only for showing: if they cannot be read, the adapter leaves them out and never lets that change the outcome.

**Whether a PAY is over** is read from two fields, not from the gateway code: the transaction's `result` and the order's `totalCapturedAmount`. The gateway code only chooses the failure code. On the sandbox every simulated failure (`DECLINED`, `EXPIRED_CARD`, `TIMED_OUT`, `ACQUIRER_SYSTEM_ERROR`, `UNSPECIFIED_FAILURE`, `UNKNOWN`) came back as `result: FAILURE` with nothing captured, and Retrieve Transaction gave the same answer afterwards. Deciding by the gateway code alone would have kept `TIMED_OUT` and `UNKNOWN` capturing forever.

| What came back | Attempt |
|---|---|
| `result: SUCCESS` and the full amount captured | `succeeded` |
| `result: FAILURE` and nothing captured | `failed`, with the failure code from the next table |
| anything else in a readable answer | stays `capturing`; reconcile reads again. Every PAY sends `order.acceptPartialAmount: false`, so a capture for less than the full amount cannot happen; if it ever did, it lands here and is never shown as paid. |
| an error with cause `INVALID_REQUEST` | `failed`, `processing_error`, and alerts (`gateway_rejected`): the request was rejected without being processed, so it is our bug |
| any other error (`SERVER_FAILED`, `SERVER_BUSY`, ...) | stays `capturing`, and alerts (`gateway_unexpected`): MPGS does not document these as "nothing happened" |
| no answer (timeout, connection reset) | stays `capturing` (5.2) |
| never sent: no connection was ever made (DNS, dial or TLS failed) | `failed`, `processing_error`. Nothing reached the gateway, so the customer can retry at once. |

| Gateway code | Failure code |
|---|---|
| `DECLINED`, `REFERRED`, `DECLINED_DO_NOT_CONTACT`, `DECLINED_AVS`, `DECLINED_AVS_CSC`, `DECLINED_PAYMENT_PLAN`, `DECLINED_PIN_REQUIRED`, `DECLINED_INVALID_PIN` | `card_declined` |
| `INSUFFICIENT_FUNDS` | `insufficient_funds` |
| `EXPIRED_CARD` | `expired_card` |
| `INVALID_CSC`, `DECLINED_CSC` | `incorrect_cvc` |
| `AUTHENTICATION_FAILED`, `NOT_ENROLLED_3D_SECURE` | `authentication_failed` |
| `BLOCKED` | `blocked` |
| `ABORTED`, `CANCELLED` | `customer_aborted` |
| `EXCEEDED_RETRY_LIMIT` | `retry_limit_exceeded` |
| `NOT_SUPPORTED` | `card_not_supported` |
| anything else | `processing_error` |

**The payer's IP.** Every PAY sends the customer's public IP as `device.ipAddress`. On the Credimax sandbox a PAY without it, or with a private address, is `BLOCKED` by the bank's own risk rule `MSO_IP_COUNTRY`, and the same PAY with a public IP is approved. So reading the right client IP (`TRUSTED_PROXIES`, 5.11) decides whether payments work at all. An empty value is worse: MPGS refuses the whole request. So an address that is not public is left out of the request, never sent empty.

**MPGS's own safety net.** On the sandbox a second PAY with a new transaction id on a captured order is rejected ("Order already has an existing successful initial transaction"), and repeating the same transaction id returns the first payment without charging again. The design does not rely on either, since we never send a second PAY on an attempt (5.2).

**Reconcile.** The job is generic: it finds attempts `capturing` for over a minute and calls the adapter's `Status`. For MPGS that is [Retrieve Transaction](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Retrieve%20Transaction.html) for transaction `capture` in the attempt's order, checked and read with the same two tables. The rule behind it: a read can always prove that a payment succeeded, but it can prove a failure only once nothing can still charge the card. While the PAY itself may still be running it proves nothing: on the sandbox (2027-01-02) a read during a PAY answered `result: FAILURE`, gateway code `UNKNOWN`, nothing captured, and the PAY came back approved half a second later. So a check in the first minute of `capturing` (after a notification, a device check or a return from the bank, or just before the attempt would expire) settles a success but never a failure; the next sweep reads again. `UNKNOWN` is the one code seen during a running PAY, and a PAY can run longer than a minute, so a read that says `UNKNOWN` is treated like "not found" below: final only after 10 minutes. When the PAY itself answers `UNKNOWN` it is over, and the attempt fails at once.

**Not found.** MPGS answers a missing transaction with HTTP 400, `INVALID_REQUEST` and "Unable to find order ... and transaction ..." (confirmed on the sandbox; `khazina/internal/clients/mpgs/hurl/retrieve-transaction.hurl` repeats the check). `INVALID_REQUEST` also means a malformed request, so the adapter reads it as not found only when the explanation names this order and this transaction. Any other error from the read alerts instead of guessing.

Not found is not final at once, because a PAY can still land after our call gave up. It is final only when `capturing_at` is more than 10 minutes old; then the attempt fails with `processing_error`. The clock is `capturing_at`, not the request log, which fails open. The PAY call's 30-second limit stays far below this window.

**Two more looks.** Failing a capture is still a bet. So whenever an attempt whose capture was sent ends `failed`, the unit of work schedules a job an hour later, in the same transaction. The job reads the capture again. If it turned up, it alerts once (`capture_after_end`) and stops; otherwise it schedules a last look a day after the failure. These looks never change the attempt; a person handles what they find. A capture that never left is not looked at again.

### 6.8 MPGS authentication mapping

Authentication is [Initiate Authentication](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Initiate%20Authentication.html) and then [Authenticate Payer](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Authenticate%20Payer.html), which must use "the same orderId and transactionId submitted on the Initiate Authentication operation". Both use the transaction id `auth`. The code is `khazina/internal/payments/mpgs/authentication.go` and `adapter.go`.

**The steps.**

1. `Start` calls Initiate Authentication. If the answer is not "available, proceed", it is read with the table below.
2. If the card's bank supports the 3-D Secure method step, `Start` stops there and returns a `device_check`: the page posts the bank's data in a hidden frame so the bank can look at the device, and waits at most 10 seconds. What Authenticate Payer will need (the return URL and the browser details) is kept in `gateway_data` meanwhile.
3. Authenticate Payer runs next: at once when there is no device check, otherwise in `Continue`. The page calls it when the check finishes. If the page never does, a job scheduled 5 seconds after the wait limit calls it, so a closed tab does not strand the attempt.
4. Every later `Continue` reads the `auth` transaction with Retrieve Transaction.

Authenticate Payer also carries what the bank's risk engine asks for: the customer's email, their phone (always stored in E.164), and their name as the name on the card. An `INVALID_REQUEST` from it fails the attempt with `processing_error`, so the customer can try again.

**Reading an answer.** The adapter first checks the answer is ours: order id, transaction `auth`, type `AUTHENTICATION`, currency, and the amount once it has been sent. A mismatch is an error and alerts (`gateway_mismatch`), so nothing is decided on it. Then the authentication status is read before the recommendation, and the first row that matches wins. The order matters: on the sandbox a failed challenge returns `AUTHENTICATION_FAILED` together with `DO_NOT_PROCEED`, and read the other way every failed OTP would tell the customer "Card declined".

| MPGS | Step | Authentication |
|---|---|---|
| `AUTHENTICATION_PENDING` with challenge data | `requires_action`: a `form_post` of `creq` to the bank's ACS URL | `three_d_secure`, no result yet |
| `AUTHENTICATION_PENDING` with no challenge, now or saved | `failed`, `processing_error`, and alerts | none |
| `AUTHENTICATION_SUCCESSFUL` | ready to charge, `authenticated` | `three_d_secure`, `authenticated` |
| `AUTHENTICATION_ATTEMPTED` | ready to charge, `attempted` | `three_d_secure`, `attempted` |
| `AUTHENTICATION_EXEMPT` | ready to charge, with `liability_shift = false`: an exemption was granted, so the merchant keeps the fraud liability | `three_d_secure`, no result |
| `AUTHENTICATION_FAILED`, `AUTHENTICATION_REJECTED` | `failed`, `authentication_failed` | `three_d_secure`, `failed` |
| `AUTHENTICATION_UNAVAILABLE`, `AUTHENTICATION_NOT_SUPPORTED` | `failed`, `authentication_unavailable` | `three_d_secure`, `unavailable` |
| any other status, recommendation `CHECK_TRANSACTION_STATUS_LATER` | stays `processing`; the page asks again while it polls (5.9) | `three_d_secure`, no result yet |
| any other status, recommendation `DO_NOT_PROCEED` or `DO_NOT_PROCEED_ABANDON_ORDER` | `failed`, `card_declined` | none |
| anything else | `failed`, `processing_error`, and alerts (`gateway_unexpected`): no money moves during authentication, so failing is safe, and the alert shows a case this table missed | none |

The last column is what the attempt keeps as its authentication method and result, on failed attempts too, so the merchant sees that 3-D Secure ran and how it ended. "None" changes nothing that was stored before. An attempt whose time runs out in `processing` gets the result `unavailable`.

Refusing a card whose bank cannot run 3-D Secure is a business decision. It gives up some sales, often on foreign cards, so the merchant never carries the fraud liability. A per-merchant setting to accept these can come later (section 8).

**What the sandbox showed** (December 2026, the official test cards):

- Frictionless: Authenticate Payer answers at once with `AUTHENTICATION_SUCCESSFUL`. The ECI is in `authentication.3ds.acsEci`.
- That answer still carries a ready-made HTML form that would post the result to our return URL. Nothing needs it, since the API answer already holds the result, so the adapter ignores it.
- Reading a pending authentication back gives no challenge data. So the adapter keeps the challenge it was given in `gateway_data`, and a second `Continue` before the customer answers can still show it.
- Cancelling at the bank and failing the challenge give the same answer, field for field. MPGS's version 100 API has no field that tells them apart, so a customer who cancels gets `authentication_failed`, never `customer_aborted`.
- Successful and attempted authentication say nothing about liability shift, so `liability_shift` stays empty for them.
- The bank's return POST carries the order id, a result and an encrypted payload. The adapter ignores all of it and reads the transaction from MPGS (5.10).
- The emulator's challenge page is a plain form, so the contract tests answer it without a browser (`clients/mpgs/mpgstest`).

### 6.8.1 MPGS notifications

MPGS can POST a [webhook notification](https://credimax.gateway.mastercard.com/api/documentation/integrationGuidelines/supportedFeatures/pickAdditionalFunctionality/webhookNotifications.html) when an order changes. Fidraq uses it so unclear results settle in seconds instead of at the next sweep. They are off until the merchant saves the secret.

**A notification is only a hint.** Its body is never trusted for state. It names an order, the order id is our attempt id, and Fidraq reads the truth from MPGS as it would without notifications. MPGS's docs say notifications are not meant for critical or real-time flows, so every guarantee holds without them. A lost, late, repeated or forged notification costs at most one extra read from MPGS.

Receiving one queues a single check job for the named attempt, and only if the attempt belongs to that gateway. The job is unique per attempt while it waits or runs, so 20 redeliveries make one job. It reads the attempt when it runs and does what any reader would:

| Attempt is | The job |
|---|---|
| `requires_action`, `processing` | continues it, as the browser does after the challenge |
| `capturing` | reconciles it; in the first minute only a success settles it (6.7) |
| ended, with a capture that was sent | reads the capture once more |
| anything else | does nothing |

**Fidraq owns finishing a payment.** A customer who approved in their bank app and closed the page must still get their payment, with notifications on or off. So the per-minute sweep queues the same check for every open attempt that expires within the next two minutes: one MPGS read per abandoned challenge, before the attempt expires. Notifications only make this faster.

**Address.** `ReceiveGatewayNotification` in `fidraq.gateway.v1`: `POST /v1/gateways/{gateway_id}/notifications` on the API host. The body is passed through raw, so each adapter parses its own format and checks its own secret, and the next gateway adds an adapter, not an endpoint. Fidraq sends this address as `order.notificationUrl` on Initiate Authentication and on PAY, which overrides any URL in the bank's portal, so the merchant never types a URL. It is sent only when the gateway has a secret and `API_URL` is a public https address.

The endpoint takes no API key. Before any database work it has two rate limits (one per sender address, high enough for MPGS, which sends every merchant's updates from a few addresses; a tighter one per gateway and sender), a 64 KiB body cap and a 1.5-second limit, because MPGS wants a 2xx within 2 seconds.

**Secret.** MPGS signs nothing. It sends the merchant's 32-character portal secret in `X-Notification-Secret`. Owners and admins paste it in the dashboard. It is encrypted like gateway passwords, bound to the gateway id, compared in constant time, and never logged or returned.

| Request | Answer |
|---|---|
| unknown gateway | 404 |
| no secret saved, or the wrong secret | 401 |
| deleted gateway | 200, so MPGS stops retrying |
| the right secret with a body that cannot be read | 200, ignored |

One portal secret is shared by every system on that MPGS merchant, so the dashboard warns that generating a new one breaks the others.

**What the dashboard shows.** Each state is a claim, and each claim needs its own evidence (`notificationsOf` in `payments/gateways.go`). The first row that matches wins:

| State | Evidence |
|---|---|
| needs a public URL | `API_URL` is not a public https address |
| not set up | no secret |
| refused | a wrong-secret notification that names an attempt of this gateway arrived after the last good one. Attempt ids are random, so a stranger who knows the gateway id cannot turn a working gateway to refused. |
| missing | a payment succeeded and no notification followed within 10 minutes |
| waiting | a secret, and nothing yet |
| receiving | a good notification since the secret was saved |

Quiet time is never evidence. The last received and refused times are columns on the gateway, written at most once a minute, and saving a new secret clears both. The 10 minutes cover MPGS's first three delivery tries (10 seconds, 30 seconds, 2 minutes); they are reasoned from MPGS's retry schedule, not measured for PAY notifications (section 8).

The code: `payments/notifications.go`, `payments/mpgs/notification.go`, `transport/gatewayapi`.

### 6.9 Errors

A payment decline is not an error: `CreateAttempt` returns the attempt as `failed` with its failure code. An error means the request itself did not work.

Services return typed errors: a kind, a reason code, the values the message needs, and the cause (`payments/errors.go`). They never return sentences. `transport/apierr` turns them into API errors for every API, following [AIP-193](https://google.aip.dev/193).

On the API host the body is AIP-193's HTTP shape, for every error the host can answer: a refused call, a bad body, a missing key, an unknown path, a wrong method, a crash.

```json
{
  "error": {
    "code": 400,
    "status": "INVALID_ARGUMENT",
    "message": "Write the amount with every decimal of SAR, as \"1500.00\". Amounts are in whole units of the currency, never in its smallest unit.",
    "details": [
      { "@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "AMOUNT_NEEDS_MINOR_DIGITS", "domain": "fidraq.com", "metadata": { "currency": "SAR", "expected": "1500.00" } },
      { "@type": "type.googleapis.com/google.rpc.LocalizedMessage", "locale": "en", "message": "…" },
      { "@type": "type.googleapis.com/google.rpc.BadRequest", "fieldViolations": [{ "field": "amount", "reason": "AMOUNT_NEEDS_MINOR_DIGITS", "description": "…" }] }
    ]
  }
}
```

`code` is the HTTP status and `status` is the name in the table below, in capitals. It is made in one place, `transport/rpc/rest.go`: a codec that Vanguard hands every error to, and the writer the router uses for what never reaches Vanguard. `fidraq.payments.v1.ErrorResponse` is the same shape as a message, so the OpenAPI file documents the body the API really sends, and a test fails if any public method documents another. The dashboard and checkout APIs speak ConnectRPC and keep Connect's own error body, with the same code, reason and details.

| Service error | Code | HTTP | Example |
|---|---|---|---|
| `ErrInvalid` | `invalid_argument` | 400 | bad amount, unknown currency |
| `ErrConflict` | `failed_precondition` | 400 | already paid, session expired, cancel while capturing |
| `ErrUnauthenticated` | `unauthenticated` | 401 | no key, or one that is unknown or revoked |
| `ErrForbidden` | `permission_denied` | 403 | a member managing gateways; a test key asked for live |
| `ErrNotFound` | `not_found` | 404 | unknown id; also another account's or mode's id, so nothing leaks |
| `ErrIdempotencyMismatch` | `already_exists` | 409 | the same idempotency key with a different request |
| `ErrAlreadyExists` | `already_exists` | 409 | a payment method domain added twice |
| `ErrRateLimited` | `resource_exhausted` | 429 | too many attempts on an intent, too many calls (5.11) |
| `ErrGateway` | `unavailable` | 503 | the gateway is down before anything was charged |
| `database.Away(err)`: `database.ErrDatabaseAway` or a failed connect | `unavailable` | 503 | the database stayed away for the whole wait, or a new connection failed right after the check passed; reason `SERVICE_UNAVAILABLE`, safe to send again; after a whole wait the pool alerts once (`database_away`), a connection that fails right after the check only logs a warning, and the request never alerts |
| `database.Full(err)`: a connect Postgres refused with too many connections (`53300`) | `unavailable` | 503 | reason `SERVICE_UNAVAILABLE`, safe to send again; raises `internal_error`, because a full database is ours to fix |
| a caller that hung up | `canceled` | 499 | a closed tab; it does not alert |
| a call out of time | `deadline_exceeded` | 504 | it does not alert |
| anything else | `internal` | 500 | our bug; it alerts (`internal_error`) |

Every error carries:

- an `ErrorInfo` with a stable reason in UPPER_SNAKE_CASE (`AMOUNT_TOO_PRECISE`, `SESSION_CANCELED`), the domain `fidraq.com`, and the values the message needs (`{"currency": "BHD"}`). Clients decide on the reason, never on the text. After v0.1.0, reasons are only ever added. They are Go constants in `internal/pkg/reason`.
- a `LocalizedMessage` in the caller's language, chosen from `Accept-Language`: Arabic or English for now, and anything else gets English.
- the plain `message`, always in English, for developers and logs.
- for a request with bad fields, a `BadRequest` naming every bad field, each with its own reason and localized message. Proto rules give reasons like `FIELD_REQUIRED` and `FIELD_PATTERN`; checks in the service name the fields they refuse too, such as `customer_details.phone` with `PHONE_INVALID`, or `customer_details.email` with `CUSTOMER_EMAIL_REQUIRED`.

Two errors carry a detail, so a client acts without another call. When `CreateAttempt` is refused because another attempt is active, the error carries that attempt. A failed gateway check carries the saved gateway and the reason to show.

**Messages** live in `khazina/internal/i18n/locales/en.toml` and `ar.toml`, one per reason. Counts use CLDR plural forms: two in English, six in Arabic, so "10 attempts" and "11 attempts" read correctly. Tests check that every reason has a message in every language and nothing else, that every language uses the same placeholders, that every reason is used, and that each place that raises an error passes exactly the values its message needs. A message that still cannot be filled at run time falls back to a generic reason and alerts (`untranslatable_error`), so a caller never sees a placeholder. Things stored for later are stored as reason codes too (a gateway's failed check), so each viewer reads them in their own language.

**Nothing internal leaks.** The reason and its values are chosen by the code that refuses the request. The cause (a gateway's refusal, a parse error, SQL) goes only to the logs.

**Alerts.** An alert is something a person must look at. Code raises one with `alerts.Raise`; a lint rule refuses alerts written as plain log fields. An alert is:

- an error-level log line with a fixed `alert` field and the ids involved, which says what happened and what to do;
- one more on the counter `fidraq_alerts_total{kind="..."}` (the OpenTelemetry metric `fidraq.alerts`).

The chart's `FidraqAlert` rule (with `metrics.prometheusRule.enabled=true`) fires whenever the counter of any kind goes up, so any Prometheus-compatible system that loads PrometheusRules pages a person through its own alert routing: Alertmanager, Grafana, PagerDuty, Slack, email. Grouping, repeats and silences are that system's job, so a bank outage that fails every reconcile try is one page, not hundreds, and every occurrence is still in the log. A counter that appears already at 1 is invisible to `increase()`, so the rule also fires for a counter above zero that was not there 10 minutes ago, which is how a new pod looks when it raises an alert in its first seconds, before Prometheus first reads it. Khazina also counts every kind from zero when it starts, so the usual case is a plain increase, and a test keeps that list of kinds complete. `promtool` tests the rule in `mise run lint:helm`: an alert in a running pod, one in a pod just started, a kind that stays quiet, and another namespace. Raising an alert never slows a payment: it is a log line and a counter, nothing is sent. An alert raised inside the unit of work is raised only after it commits.

An earlier version also POSTed each alert to an `ALERT_WEBHOOK_URL`. It was removed: its own JSON shape did not match what Slack or Discord accept, and it duplicated, worse, what alert routing already does.

| Alert | Means |
|---|---|
| `capture_unresolved` | an attempt has been `capturing` for over an hour |
| `capture_after_end` | a payment turned up for an attempt we had already ended; refund it |
| `paid_before_capture` | a gateway reported a payment before we captured |
| `gateway_mismatch` | a gateway answer does not match its request |
| `gateway_rejected` | MPGS refused a capture without processing it |
| `gateway_unexpected` | an error or an answer the adapter does not know |
| `gateway_check_failed` | a gateway with routes failed its check (6.10) |
| `gateway_currency_lost` | an active gateway stopped taking a currency (6.10) |
| `database_away` | the database did not accept connections for the whole wait; once for each outage on each pod, not once for each request |
| `internal_error` | a call failed with an unexpected error |
| `untranslatable_error` | an error had no message for its values |

An MPGS error with cause `SERVER_FAILED` carries a `supportCode` to quote to the bank; the alert includes it. The merchant sees trouble too: a payment whose attempt has been capturing for over an hour shows "Needs attention" on its page and in the payments list. The database has its own alerts (section 9).

The code: `transport/apierr`, `internal/pkg/reason`, `internal/i18n`, `internal/alerts`.

### 6.10 Gateway service

The dashboard's door for connecting a merchant's gateway: `khazina/internal/payments/gateways.go` and `routes.go`. It is a dashboard-only API (`fidraq.dashboard.gateway.v1`); a key cannot reach it.

**Connecting a gateway:**

1. The merchant enters a name, the MPGS host, the merchant id and the API password.
2. The gateway is saved inactive, with the password encrypted. It needs an id first, so its check is logged in `gateway_requests` like any other call. Connecting the same merchant (type, host and merchant id) again in the same mode is `ErrConflict`, by a unique index, so retries never pile up copies.
3. The check calls `Capabilities`, which for MPGS is Payment Options Inquiry on API version 100. Success stores the card brands and currencies the merchant's account takes.
4. Activation, if the latest check passed. Activating routes every ISO 4217 currency the gateway takes to it, moving each off whichever gateway had it. The dashboard asks before it moves a currency, naming what moves and from where. A gateway that takes no currency cannot be activated (`GATEWAY_TAKES_NO_CURRENCY`). Deactivating removes its routes.

A gateway is active when it has at least one route. This is the first step of routing (section 10): one gateway per currency, chosen by the merchant.

**The host must be a Mastercard Gateway host:** `{bank}.gateway.mastercard.com` or `{region}-gateway.mastercard.com`. Any other host, an IP or a port is refused before anything is sent, for two reasons. The checkout page loads the gateway's card-form script from this host, so a host the merchant controls would run their code on our checkout. And the server would call any address it is given, which could be used to probe internal machines. The rule is checked again each time a stored gateway is turned into an adapter. No bank is known to run MPGS on its own domain; if one turns up, a server setting for extra hosts is added then.

**When a check fails:**

| What happened | What the merchant is told |
|---|---|
| MPGS answers 401 (a wrong password, or a merchant id it does not know) | check the merchant id, password and host |
| nothing answers on the host | the gateway could not be reached; trying again may work |
| any other refusal | the host may not support version 100 |
| the stored password can no longer be decrypted | set the password again |

A failed check stores its time and its reason code and leaves everything else alone. The gateway keeps its last capabilities and its routes, because a bank outage should not switch payments off. But it alerts (`gateway_check_failed`) when the gateway has routes, and a gateway whose latest check failed cannot be activated. The next check that passes clears it. Checks run from the dashboard's button and from a daily job (6.11).

**Routes change in one place.** Every route change runs in a transaction that first locks every gateway of the account and mode, in id order. Two activations at once cannot leave a currency on two gateways or on none.

- When a check finds an active gateway now takes fewer currencies, the dropped ones lose their route and alert (`gateway_currency_lost`), since their payments stop until another gateway takes them. A new currency is routed to it only if no other gateway has it.
- A check that passes but lists no currency at all changes no route and alerts. An empty answer is far more likely a glitch at the bank than a merchant who suddenly takes nothing.
- Inserting an attempt takes a share lock on its gateway and then, in a separate statement, checks the gateway still takes the intent's currency (`GATEWAY_INACTIVE` otherwise). It must be its own statement: at read committed, a condition inside the locking statement is judged on the snapshot taken before the lock wait, and would miss a deactivation that committed meanwhile.

**Rules that keep payments in flight safe:**

- An attempt always uses its own gateway. Activating, deactivating or deleting a gateway only changes which gateway new attempts use; an attempt in 3-D Secure or capturing finishes where it started, and reconcile still finds it.
- A gateway's identity never changes: its type, host and merchant id are fixed. A different MPGS merchant is a new gateway.
- Only the password can be replaced, with its own method, and replacing it checks the new one first. A refused password changes nothing, and the old one keeps working.
- A check takes up to 30 seconds, and another change can land meanwhile. So every write after a check applies only if the stored password is still the one that was checked, and touches only its own columns. Without this, a refresh that began before a password change would put the old password back.
- Delete is soft: the row stays, so history and attempts in flight still resolve it. Only a checked, not deleted gateway can hold a route (section 4).

**Secrets.** The password is never returned by the API, only whether it is set, and never logged. It is encrypted with AES-GCM under `ENCRYPTION_KEY` (32 bytes, base64, required at startup). A key version byte leads the stored value, so the key can be rotated later; a value whose version the server does not have is a loud error. The key version and the gateway's id are bound into the encryption, so a stored value copied onto another gateway does not decrypt. Notification secrets and webhook signing secrets are sealed the same way, each bound to its own row and purpose.

The code: `payments/gateways.go`, `payments/routes.go`, `payments/adapters.go`, `payments/mpgs/credentials.go`.

### 6.11 Jobs

Background work runs on [River](https://riverqueue.com), a job queue in Postgres. A job can be queued in the same transaction as the change that needs it, and nothing else has to run. River has its own `river` schema and one client in the server, but each area owns its jobs: a job's kind starts with its area, its worker lives in the area's package, and each area has its own queue, so a slow bank never holds up another area's work.

| Job | When | What it does |
|---|---|---|
| `payments.attempts_reconcile_due` | every minute | queues `payments.attempts_reconcile` for each attempt `capturing` for over a minute |
| `payments.attempts_reconcile` | queued by the sweep | asks the adapter and settles the attempt (5.2) |
| `payments.attempts_check` | a gateway notification; the sweep, for attempts about to expire; after a device check's wait limit; 10 seconds after the customer came back from the bank | one read from the gateway for one attempt (6.8, 6.8.1) |
| `payments.attempts_watch_capture` | an hour after an attempt starts capturing | alerts `capture_unresolved` if it still is |
| `payments.attempts_recheck_capture` | an hour, then a day, after a sent capture ends `failed` | reads the capture again; alerts once if it turned up (6.7) |
| `payments.expiry_due` | every minute | queues `payments.sessions_expire`, `payments.attempts_expire` and `payments.attempts_fail_stuck` for rows past their time (5.6), and the last look of 6.8.1 |
| `payments.gateways_refresh_due` | daily at 03:00 UTC | queues `payments.gateways_refresh` for each gateway with routes (6.10) |
| `payments.idempotency_keys_forget` | hourly | deletes expired idempotency keys |
| `webhooks.deliver` | an event with a listening endpoint; each retry | signs and sends one delivery (6.4.3) |
| `webhooks.endpoint_turned_off` | an endpoint is turned off after three days | emails the account's owners and admins |
| `webhooks.events_cleanup` | hourly | deletes events older than 30 days |
| `identity.cleanup` | hourly | deletes ended sessions, expired sign-ins and old sign-in counters |

How they stay safe:

- **Jobs decide nothing on their own.** Every job acts through the same core functions and locked unit of work as the services, and checks the row again under its locks. A job that runs late, twice, or after a customer already acted changes nothing.
- **One job per row.** A job queued per row is unique by its arguments while it waits or runs. A sweep that runs again before the last one finished queues nothing twice.
- **Sweeps page through every due row**, by time and then id, so rows that cannot move yet never hide newer ones.
- **Gateway calls have their own queue**, `payments_gateway`, with 4 workers, so a backlog never floods the bank. The rest of payments runs on `payments_default`; webhooks, identity and alerts each have their own.
- **Periodic jobs run on the elected leader only**, so several pods never sweep twice. The daily refresh has a fixed hour so deploys neither repeat nor delay it.
- **A job that fails is retried with backoff.** A row gone before its job ran ends the job quietly.

On shutdown the server stops taking requests and stops the job runner together, within 25 seconds. Running jobs get 15 seconds to finish; then River cancels them and they are retried. A job left marked running by a killed pod is rescued after 5 minutes. The database pool defaults to 20 connections per pod, unless `pool_max_conns` is set in `DATABASE_URL`, so three pods during a rollout (60) stay well under Postgres's default limit of 100, with room for migrations and CloudNativePG's own connections. When the database stops accepting connections, as it does for some seconds when its writer moves to another server or restarts (4 to 6 seconds measured for a CloudNativePG switchover, 8 seen on the hosted cluster, 13 for an in-place restart), the pool waits up to 20 seconds for it before opening a connection, so requests and jobs that arrive in that time are slower instead of failing. 20 seconds stays under the server's 30-second write timeout, so a request that gives up still gets an answer. The wait is a login that is thrown away, made before each new pooled connection; requests that wait share one. Every connection is pinged when it leaves the pool, one round trip with the same 2-second limit as a try, so a connection the old writer dropped or stopped answering on is never handed to a request. A connection whose ping fails with an answer, such as one Postgres closed, is dropped alone and the rest of the pool stays. When a ping gets no answer within its 2 seconds, the pool drops every idle connection at once, because they all went to the same writer, and opens a new one after the check, so a request never waits 2 seconds on one dead connection after another; connections in use at that moment are closed when they come back. Each connection remembers which generation of the pool opened it, so one outage drops the idle connections once, however many requests meet it, and connections opened after the drop are left alone; one that was still being opened at that moment is closed after its first use. Two things are accepted: a caller whose own limit is under 2 seconds, such as a gateway notification, drops only the connection it was given, so the drop of the rest waits for the first request with more time; and a database that is alive but takes over 2 seconds to answer a ping gets its connections opened again, which the warning and the counter make visible. Each drop logs a warning with the ping's error and the number of idle connections at that moment, and counts one on `fidraq_database_pool_resets_total` (the OpenTelemetry metric `fidraq.database.pool.resets`). What waits: a refused or dropped connection, a connection that never answers, and Postgres answering that it is starting up or shutting down (`57P03` cannot_connect_now, `57P01` admin_shutdown, `57P02` crash_shutdown; see [Postgres error codes](https://www.postgresql.org/docs/current/errcodes-appendix.html)). Each try inside the wait gets 2 seconds of its own and is made again after a short pause, so a try that hangs on the old writer's address cannot use up the whole wait; a healthy login takes milliseconds. The migration runner's tries at startup share the same 2-second limit. Any other answer from Postgres, such as a wrong password, a missing database or too many connections, fails at once. After the wait the request fails with `database.ErrDatabaseAway`, which carries no context error, so it is never reported as the caller's own timeout: a request that waited the whole 20 seconds is answered 503 `unavailable` with the reason `SERVICE_UNAVAILABLE` by the APIs and by the checkout pages, and the pool raises one `database_away` alert for the outage, again only after a connection has worked and the database has gone away once more. A caller with a shorter limit of its own gets its timeout instead: gateway notifications allow 1.5 seconds and answer 504, which the gateway retries. A connection that fails right after the check passed, whether it is refused, dropped or never answers, counts as the database being away too: the request is answered 503 `unavailable` with the reason `SERVICE_UNAVAILABLE`, like one that waited the whole 20 seconds, with a warning in the log and no alert. The connection the pool opens after the check has the same 2-second limit as a try, instead of pgxpool's default of 2 minutes, so one that never answers fails its request after 2 seconds for each address the database's name resolves to, gives its place in the pool back, and the next request checks for the writer again. `database.Away` is the one place that decides this: it is true for `ErrDatabaseAway` and for a pgx connect error, unless Postgres itself refused the login for another reason than starting up or shutting down, which stays 500. One refusal is answered 503 as well and keeps its `internal_error` alert: too many connections (`53300`), which the caller can try again but which is ours to fix. A caller's own time limit never looks like that, because the pool connects on its own context and hands a caller that gave up a bare context error, so it stays 504. The pool does not try that connection again itself, because pgxpool opens it in its own code with no way to retry it, and River needs the real `*pgxpool.Pool`, so the pool cannot be wrapped either; the check before it is the part that waits and retries. Looking up the database's name has the same limit. `DATABASE_URL` is expected to hold one database address: with several, a try of the check gets 2 seconds for all of them together. A `connect_timeout` in it above 2 seconds is lowered to 2, and a lower one is kept. Work already on a connection when the writer stopped fails and is not retried. The public `/health` pings through the pool, so while the writer is away it answers after the wait instead of at once. Starting up is different: the migration runner waits 2 minutes for its first connection whatever the reason, because a new pod has nothing to serve yet, and a move during a migration stops that pod, which Kubernetes starts again while the old pods keep serving. Every connection the runner opens after the first has the same 2-second limit as a try, so one that never answers stops the pod in the same way instead of holding it. A middleware gives every job a logger carrying its kind, id and try, so a job logs and alerts like a request does.

The code: `payments/jobs.go`, `webhooks/jobs.go`, `identity/jobs.go`, `server/jobs.go`.

### 6.12 Observability

khazina speaks [OpenTelemetry](https://opentelemetry.io), so each operator picks their own tools and nothing is bundled. With no settings it writes JSON logs to stderr and serves Prometheus metrics on the admin port. Every other choice is a standard `OTEL_*` setting.

| Signal | Always | Optional |
|---|---|---|
| Logs | JSON on stderr; with tracing on, lines logged for a request or job carry its `trace_id` and `span_id` | pushed over OTLP with `OTEL_LOGS_EXPORTER=otlp` |
| Metrics | Prometheus `/metrics` on the admin port | pushed over OTLP when an OTLP endpoint is set |
| Traces | none | exported over OTLP when an OTLP endpoint is set |
| Profiles | pprof on the admin port, on demand | none |

Logs stay on the process's own output even when they are pushed, because that is what survives a crash or a slow log backend. Pushing logs is opt-in by name, not turned on by setting an endpoint, so an operator who runs a log agent and sets the endpoint for traces does not get every line twice. The image is stamped with its release version, which every signal carries as `service.version`.

**Admin port.** `ADMIN_ADDR` serves `/metrics`, `/livez`, `/readyz` and `/debug/pprof/`. Profiles and metrics show internals, so it listens on `127.0.0.1:9464` by default. The container image sets `:9464` so Prometheus and the kubelet can reach it inside the cluster; never publish it to the internet. `/livez` answers while the process runs. `/readyz` answers once the server is listening and fails as soon as shutdown begins. Neither checks Postgres: every pod shares one database, so restarting pods during a database outage turns a slowdown into a full outage and fixes nothing. The public port's `/health` does ping the database; it is for load balancers and tunnels. A load balancer only notices `/readyz` at its next probe, so the Helm chart adds a `preStop` pause that keeps the server answering until it has.

**Traces.** Spans are made at the edges, so business code never mentions tracing: one per HTTP request, one per RPC, one per SQL query (named after its sqlc query, such as `LockPaymentIntent`), one per bank call, and one per River job, linked to the request that queued it.

- Every change to a payment tags its span with the `pi_` id and the mode, and bank calls add the `att_` and `gw_` ids, so a payment's whole story can be found by its id.
- Bank call spans record only the bank's origin, never the path, which holds the merchant id.
- Request spans record the route (`http.route`, like `/c/{session}`) and set `url.path` to `REDACTED` when the span starts, and access lines log the route, never the path: a checkout session id in a URL works like a password, and logs and traces leave the cluster. Every line logged inside an RPC carries its `procedure`, so an alert names the call it came from.
- Every request gets its own `req_` id from Khazina, never from the caller. It is on every log line of the request as `req_id`, on its span as `fidraq.request_id`, and in the `Request-Id` response header, so a merchant can quote it. A caller's own `X-Request-Id` is logged as `client_request_id` only when it is one header of at most 64 letters, digits, `.`, `_` or `-`; anything else is dropped, so a caller can neither choose our id nor flood the logs.
- A `traceparent` header from the internet never becomes our trace. Public requests start their own trace and only link to the caller's.
- Our trace headers are never sent to the bank.

**Business metrics** are counted in one place: the unit of work, after its transaction commits, from the status change itself. They carry no account or payment ids, which would overwhelm any metrics store; those belong in traces and logs.

| Metric | What it answers |
|---|---|
| `fidraq.payments.attempts` by `outcome`, `environment`, `payment_method` | are payments going through |
| `fidraq.payments.failures` by `code` | why they fail |
| `fidraq.payments.capture.duration` | how long the bank takes to confirm a capture |
| `fidraq.payments.captures.unresolved` | money waiting on the bank for over an hour, read from Postgres at each scrape with a one-second limit |
| `fidraq.payments.authentications` by `method`, `result` | how 3-D Secure ends, including customers who abandon the challenge |
| `fidraq.alerts` by `kind` | what needed a person |

HTTP, RPC, database, pool, River and Go runtime metrics come from the instrumentation libraries under OpenTelemetry's standard names. Metrics are not a ledger: they live in memory and a crash can lose the last seconds. Anything shown to a merchant or used to count money is read from Postgres.

**Dashboards.** `deploy/helm/fidraq/dashboards/` holds two Grafana dashboards: payments (success rate, money waiting, failure reasons, capture time, 3-D Secure, alerts) and system (requests, slow calls, bank calls, the database pool, jobs, memory). The chart can ship them as a ConfigMap for Grafana's sidecar, and can add scrape targets for khazina and Postgres. Fidraq never installs Grafana. In development, `mise run dev` starts Grafana's all-in-one image on `localhost:3300`, loads both dashboards, and runs khazina pushing all three signals to it.

The code: `khazina/internal/telemetry`, `server/admin.go`, `payments/metrics.go`.

## 7. Alternatives considered

**An event-driven core.** Attempts would advance by publishing and consuming events. Decoupled and auditable, but capture needs strong consistency at that moment (row locks, the one-capture index, writing "capturing" first), and an event bus makes those eventually consistent, adding ordering and duplicate problems exactly where a mistake charges twice. Chosen instead: a synchronous state machine for money, and events written in the same transaction for everything that reacts to money.

**Microservices.** Separate services for checkout, payments and gateway adapters. Independent deploys, but network calls, no shared transactions, harder debugging, and self-hosters would run several services. Chosen instead: one binary, with areas as Go packages and lint rules on their imports.

**Card-specific attempt statuses** (`ready_to_authenticate`, `awaiting_authentication_result`, `ready_to_capture`). Precise for MPGS, but they bake one provider's flow into an enum that is hard to change. Chosen instead: neutral statuses, `next_action`, and `gateway_data` owned by the adapter.

**Logic reading the log.** The first code found the previous step's reference in the log of gateway calls. The attempt now holds the state; the log is for people and disputes.

**A business-level operations log** (operation type, transaction id, succeeded or declined per call). Every field dragged a gateway concept into the core, and not every gateway has a transaction id per call. Chosen instead: an HTTP-level request log with no business fields; the outcome lives on the attempt.

**Random transaction ids saved before each call.** Safe if saved in the same commit that sets `capturing`, but one more thing to get right. Deterministic ids need nothing saved.

**Prepared commands for gateway calls.** The adapter would return a call to run later, so the service could log it and save its id first. The request recorder and deterministic ids give the same safety with less machinery.

**Deriving the gateway reference instead of storing it.** With MPGS the attempt id is the order id, so the reference could be computed on read. It is stored on the attempt instead, because computing it needs the gateway's type on every read, and gateways that assign their own ids will fill the same column from their answers.

**"Gateway" and "connector" as two names.** Two nouns for nearly one thing. Chosen instead: "gateway" everywhere in data and API, and "gateway adapter" for the code.

**Parallel attempts per intent.** Several attempts could be open at once, with the intent's status a summary of them. It handled an edge case nobody needs and was more complex than Stripe, whose intent has one try at a time. Chosen instead: one active attempt per intent, by a unique index, with an explicit take-over for a second window.

**One links table with a payment limit, for one-time and reusable links.** The limit had to be checked as a capture starts, under a lock on the link, which put links inside the money path. Chosen instead: a one-time request is a checkout session, which already pays at most once, and links are reusable with no limit.

**Text columns with CHECK constraints for statuses.** Easy to change, but the list lives in two places, SQL and hand-written Go. Chosen instead: Postgres enums, from which sqlc generates the Go types. Removing a value is hard, but statuses only grow.

**One schema, with the membership join inside payments' queries.** No extra lookup per request, but payments' SQL knew identity's tables, and splitting the areas later would have meant rewriting every query. Chosen instead: a schema per area and a `Scope` from identity.

**Relationship-based permissions (Zanzibar, as in SpiceDB or OpenFGA).** Fine-grained sharing across huge graphs, but it needs its own service and consistency model, and Fidraq's question is only "what may this person do on this account". Chosen instead: roles mapped to permissions in one table. Payments only asks for permissions, so a later change touches identity alone.

**Trusting what a gateway notification says.** Faster, since no read is needed. But MPGS signs nothing, and its docs say notifications are not for critical flows. Chosen instead: a notification only names an attempt, and Fidraq reads the truth from MPGS (6.8.1).

**A page token or a sequence number for catching up on events.** Both skip an event written by a transaction that commits late. Chosen instead: continue after an event id, ordered by the writing transaction and held back behind the oldest transaction still running (6.4.3).

**No publishable key, or an optional one.** The client secret alone opens a session, and that is still all the security there is. But without a key the page cannot say whose integration it is before a session exists, which Apple Pay's domain check, wallet buttons and saved cards will need, and nothing catches a test page pointed at a live session. Making it optional would leave two kinds of integration forever, and it can never be made required later. Chosen instead: a required key from the first release (6.4.2).

**A stored, rotatable publishable key.** A row per account and mode, a lookup on every checkout call including polling, and a roll flow with a grace period, for a value that is public and grants nothing. Stripe's own cannot be expired. Chosen instead: a key derived from the account id, with room to accept stored keys later.

**Hand-written REST handlers.** A second code path beside Connect, with its own auth, limits and errors to keep the same. Chosen instead: one set of handlers, with REST served from the proto annotations.

**ConnectRPC and gRPC on the API host.** They came for free with the handlers, but every protocol a public host answers is one more thing to keep stable and to test, and their errors have another shape. The API host serves REST only; the dashboard keeps ConnectRPC on its own host (6.4).

**golang-migrate for migrations.** It marks a version dirty in one step and clean in another, so a pod killed part way leaves a mark for a person to clear. Chosen instead: our own small runner, which applies a file and records its version in one transaction (section 9).

**Shell scripts and a nightly dump for backups.** A nightly `pg_dump` alone can lose a day of payments, and the first backups were shell scripts with no tests. Chosen instead: Barman Cloud through the CloudNativePG Barman Cloud plugin, which ships every change within a minute and a full backup every night.

**A serverless host with a hosted Postgres.** Fine for a demo. But the rate limiters live in memory and River's workers want long-running processes. Chosen instead: containers on Kubernetes.

**Docker Compose for one server, beside Kubernetes.** A second way to run Fidraq meant a second backup program (our own Postgres image with Barman and a Go tool), a second set of settings and twice the paths to keep right: an upload-checksum override had to be found and removed in both. Chosen instead: only the Helm chart, with one server running k3s as the small start.

**FSL instead of AGPL.** The Functional Source License stops competing hosted services for two years, but it is not an open-source license: people and companies treat it as source-available, and many will not touch it. AGPL-3.0 only (`LICENSE`) is a license everyone already knows, and it still means anyone who runs a changed Fidraq as a service must publish their changes.

**Tunnels for the end-to-end tests.** 3-D Secure needs a public https address, so the tests run behind a tunnel. Three were tried:

- localtunnel dropped answers with 502s, so tests failed on the tunnel rather than on Fidraq.
- Cloudflare quick tunnels need no account, but they are rate-limited per address, which stopped the tests. They remain the fallback when no token is set, which is what pull requests from forks get.
- Chosen: our own named Cloudflare tunnels with fixed hostnames, made by `mise run setup:tunnels`. Each run holds a tunnel token, not a Cloudflare API token: a tunnel token can only connect its own tunnel, so no account-wide key is kept anywhere. CI runs queue one at a time on their tunnel.

## 8. Risks and open questions

Every outside fact this design relies on comes from the provider's official documentation or from a run against the real thing, and is stated where the design uses it. The MPGS facts were run against the Credimax sandbox in December 2026 with the official test cards. Each is now a Go test against the sandbox (`mise run test:mpgs`, never part of `mise run check`, which needs no credentials), and the adapter's scenarios replay MPGS's recorded answers in the normal tests (`khazina/internal/payments/mpgs/testdata`). This section lists only what is still open at v0.1.

**To prove with the release candidate, before v0.1.0:**

- The Helm chart and the backups have not yet carried a real payment on a real server. That is what the release candidate is for (section 9).

**To ask the acquiring bank before going live with it:**

- mada on Mastercard. On the Credimax sandbox (a Bahraini merchant, BHD) a mada Mastercard card gets `AUTHENTICATION_NOT_SUPPORTED`, which Fidraq refuses (6.8). A Saudi acquirer will route mada differently. If mada Mastercard cards cannot run 3-D Secure there, refusing them would refuse a large share of Saudi debit cards, and the per-merchant setting to accept unauthenticated payments becomes urgent.
- A real bank's challenge page. The sandbox's 3-D Secure emulator is not a real issuer (MPGS: the test cards "do not replicate the behavior of Access Control Servers"). How a challenge behaves when left alone or opened twice is confirmed for the emulator only, and the checkout keeps a fallback for each (5.9).
- The risk rule on the payer's IP. The sandbox blocks a PAY without a public payer IP (6.7). Whether each bank's live merchant has the same rule is not known.

**Accepted for v0.1:**

- Refunds and voids happen in the bank's portal, and Fidraq does not see them: a refunded payment still shows as succeeded. The bank would not grant Refund or Void on the test merchant, so that money path could not be measured and was moved after v0.1 (section 10).
- The notification "missing" state rests on 10 minutes reasoned from MPGS's retry schedule, not on measured PAY notifications (6.8.1). If real deliveries come close to it, the grace follows the measurement.
- Rate limits live in memory in each pod, so with several pods the real limit is a little higher (5.11). Fine for stopping abuse.
- Catching up on events waits behind the oldest open transaction in the whole database (6.4.3). A long migration or a stuck transaction delays `ListEvents`, never loses an event.
- `ENCRYPTION_KEY` can be rotated by design, since stored values carry a key version, but the server loads one key today. Rotating it needs a release that loads two. The checkout's client secrets use a key derived from it, so changing it turns every open session's secret off (5.10).
- Bank-hosted MPGS instances may not support API version 100. The check on connect catches it (6.10).
- The gateway itself down for a long time: attempts stay `capturing`, reconcile keeps trying, and the one-hour alert reaches a person.

**Compliance and legal, before the first live merchant on hosted Fidraq:**

- PCI DSS. Card data only ever enters the gateway's hosted fields, which keeps scope small but not zero. Hosted Fidraq serves the page around those fields, so it is a service provider; merchants using it would fill SAQ A, whose v4.0.1 eligibility asks that their pages are protected against script attacks ([PCI SSC FAQ](https://pcisecuritystandards.org/faq/articles/Frequently_Asked_Question/how-does-an-e-commerce-merchant-meet-the-saq-a-eligibility-criteria-for-scripts)). Unverified against the official SAQ documents: which SAQ a self-hosting merchant, or a merchant's own page using fidraq.js, falls under (SAQ A or the larger SAQ A-EP). Read them and ask the bank what it requires. PCI SSC forbids claiming "PCI compliant" or showing compliance logos ([FAQ](https://www.pcisecuritystandards.org/faq/articles/Frequently_Asked_Question/Does-PCI-SSC-provide-a-PCI-DSS-Compliant-logo)); the proof is an Attestation of Compliance shared on request.
- A merchant agreement, a data processing agreement and a privacy policy for payers, reviewed by a lawyer in Saudi Arabia or Bahrain.
- Card network logo rules (Visa, Mastercard, mada). The small card marks on the checkout have not been checked against each network's logo rules.

**Before the feature that needs them:**

- Apple Pay (v0.1.1): merchant certificates and domain verification, and whether each bank enables wallets on the merchant's MID.
- Co-badged cards (mada, Benefit with Visa or Mastercard): which network is used is often decided by the acquirer; the checkout may need separate buttons for local networks.
- Unverified: how Benefit, KNET, BenefitPay and STC Pay work. What section 10 says about them is general knowledge and must be checked against their official docs before any adapter is designed.

## 9. Rollout

### Migrations

Migrations run when khazina starts, so one release works on one server or many pods with no separate step to forget. The runner is `khazina/internal/database/database.go`.

- All of them run under one Postgres advisory lock. When several pods start together, the first migrates and the rest wait, then find nothing to do.
- Each `*.up.sql` file is applied and its version recorded in one transaction, so "applied" and "recorded" can never disagree. A pod killed part way committed both or neither.
- A test refuses `BEGIN`, `COMMIT`, `VACUUM` and anything `CONCURRENTLY` in a migration, since none can run inside that transaction.
- A database newer than the build is left as it is, not refused, so a rollback or an old pod restarting mid-rollout still starts. That is why every migration must keep the previous release working: add, then use, then remove, in separate releases.
- Each area has its own schema and its own version table (`identity`, `payments`). River's tables go in the `river` schema with River's own migrator, which keeps its own record.
- Adding an enum value and first using it go in separate migrations: Postgres does not allow a new value to be used in the transaction that added it ([ALTER TYPE](https://www.postgresql.org/docs/current/sql-altertype.html)).
- Until v0.1.0 the schema is one file per area, `00001_init.up.sql`, edited in place. After the tag, migrations are only ever added.
- `khazina migrate` migrates without serving.

### Tests

Tests run against real things, not mocks, in four layers:

- **Integration tests on a real Postgres:** services, the unit of work, locks and races. Most tests live here. Each test gets its own database, cloned from a migrated template.
- **The fake gateway** stands in for the bank in those tests. It can approve, decline, time out after sending, or answer late. A test holds it to reality: for each outcome the sandbox can also produce, the fake must return the same step as the MPGS adapter returns for the recorded sandbox answer (`TestFakeMatchesRecordedReality`).
- **Contract tests against the MPGS sandbox,** run on demand with credentials (`mise run test:mpgs`). If the provider changes behavior, one of these fails before production does.
- **Playwright end-to-end tests:** a real browser, the real dashboard, real payments with a real 3-D Secure challenge on the sandbox, the REST API, webhooks and gateway notifications, behind a public tunnel (`mise run test:e2e`).

`mise run check` is everything CI checks, in one command: generated code is fresh, every lint, and the tests of the first two layers. It runs on every pull request, and again before any release is built.

### What a release is

One git tag builds everything, all with the same version (`.github/workflows/release.yaml`):

| Artifact | Where |
|---|---|
| the server | `ghcr.io/fidraq/fidraq/khazina` |
| the dashboard | `ghcr.io/fidraq/fidraq/diwan` |
| the Helm chart | `oci://ghcr.io/fidraq/charts/fidraq` |

The images are built for amd64 and arm64, and khazina and diwan run as a non-root user. Nothing is built by hand.

One way to run it ships in this repository, safe by default: **a Helm chart** (`deploy/helm/fidraq`), on one server with k3s or on any Kubernetes cluster. Two replicas of khazina and diwan that roll with no downtime, network policies, and Postgres run by [CloudNativePG](https://cloudnative-pg.io). Two Postgres instances by default: a change counts as saved once both have it, so the replica takes over without losing a payment confirmed while it was healthy, and the writer carries on alone while the replica is down.

**Backups are on by default**, and the chart does not install without a bucket unless backups are turned off on purpose. Postgres sends every change to an S3 bucket within a minute and a full backup every night, kept 30 days. A restore always makes a new database under its own name, to the latest change or to a chosen moment, and never touches the old one. Backups raise their own alerts: a log that cannot be copied or is late, and a nightly backup that failed or is missing. They are Prometheus rules in the chart. Two more rules page when nothing collects the API's or Postgres's metrics, since then no other rule can fire.

### The path to v0.1.0

The tag `v0.1.0` is the very last step, because a tag publishes images and a chart for everyone.

1. Merge `schema-redesign` into `main`.
2. release-please opens the release pull request.
3. Tag `v0.1.0-rc.1`. CI runs the full check, then builds the two images and the chart.
4. Deploy the release candidate to Hetzner with the public chart: k3s on one node, CloudNativePG, backups to Amazon S3 with Object Lock. The hosted setup lives in a separate private repository.
5. Prove it for real: a real payment, a backup, and a restore from that backup. If something needs fixing, fix it and tag `rc.2`.
6. Tag `v0.1.0` on the proven commit, and make the repository public.

From `v0.1.0` on, the public API is frozen: `lint:breaking` compares every change with that tag (6.4).

v0.1.1 adds Apple Pay, from this same design (5.7).

## 10. Designed for later

None of this is in v0.1. Each item is additive: new enum values, new tables or new columns, never a change to what v0.1 builds.

**Next:**

- **Apple Pay under MPGS (v0.1.1).** The plan is in 5.7. The schema and the contract already have room: an Apple Pay payment is a card payment that names its wallet, `device` is an authentication method, and a method with no customer step goes from `Start` straight to capture. The checkout API's `method` is a `oneof` with one member, `card`, so Apple Pay joins it without breaking a client. Payment method domains gain a wallet status, and a method that checks the domain serves the wallet's file.
- **Easy MPGS onboarding in the dashboard**, after Apple Pay: a home that walks a new merchant from sign-in to a first payment on the page itself, built on the gateway service's connect, check and activate.

**Money:**

- **Refunds and voids** from Fidraq, as one `refunds` table; the intent stays `succeeded`. The merchant only asks for a refund and the adapter picks how: a void before the payment settles (cheaper, and the charge disappears from the customer's statement), otherwise a refund. Stripe works the same way: "Refunds issued shortly after the original charge appear in the form of a reversal instead of a refund" ([Refunds](https://docs.stripe.com/refunds)). MPGS: "Typically voids will only be successful when processed not long after the original transaction" ([Void](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Void.html)). Same safety as capture: deterministic transaction ids, the state written before the call, reconcile for unknown outcomes, and never a refund after a void whose outcome is unknown. Until then refunds are made in the bank's portal, and the payment's page shows the gateway reference to find it there.
- **Tokens and agreements: saved cards and recurring payments.** `payment_methods` (the card, gateway-neutral) → `payment_method_tokens` (one per gateway that stored it) → agreements (permission for future charges: one per subscription, created by a customer-present payment with 3-D Secure and used by merchant-initiated charges on the same gateway; the MPGS adapter maps one to an MPGS agreement). Saving a card without charging it is a setup flow in the same state machine style as payment intents. Attempts gain a payment method, intents a customer. A `customers` table arrives with them, created by the merchant through the API. The contact details on sessions stay as they are: a snapshot of what was entered on that page, never merged into customers.
- **Payment links with a limit** (sell exactly N). The link reserves a slot when it opens a session and an expired session frees it, like a ticket hold. Each session pays at most once, so the link can never pass its limit, and the money path still never touches links.

**Gateways:**

- **Routing by capabilities and priority.** Today a currency has one gateway, chosen by the merchant (`gateway_routes`), and each gateway's checked capabilities (card brands, currencies) are already stored. The router builds on both: filter gateways by capability, skip unhealthy ones, pick by priority. A saved card always goes to the gateway that holds its token. Declines and unknown outcomes are never retried on another gateway. A bank's split (a recurring MID, a MID per currency) is several gateways in one account, never several accounts.
- **More gateway adapters.** CyberSource, STC Pay and BenefitPay (approval in an app or by OTP), redirect gateways (Benefit, KNET), BNPL (which needs an `authorized` status). Each adds enum values, an adapter and a card-form driver for the page; attempt statuses, `next_action`, `gateway_data` and `payment_method_details` already cover them. Networks that need their own gateway appear as separate payment methods in the checkout, so the customer's choice of button is the routing decision.
- **A test gateway.** The fake adapter from the tests offered as a gateway type in test mode, so a self-hoster can try a full payment without any bank credentials.
- **Notification history.** Notifications are hints, so v0.1 keeps only the last received and refused times. A log beside `gateway_requests` can come with a gateway whose callbacks carry state that cannot be read back.

**API and dashboard:**

- **Intents without a session.** Merchants with their own order system skip sessions and drive an intent with a per-intent client secret, through the same payment element. Sessions gain a `mode` (`payment`, `setup`).
- **Restricted keys and key rolling.** A restricted key is a smaller permission set in identity; payments already asks for permissions, never roles.
- **Team management, passkeys and Google sign-in.** Owner and admin part when teams arrive.
- **Emails.** A receipt for the customer and a "you were paid" note for the merchant, sent by jobs from the events.
- **Local webhook testing.** Webhooks reach only public addresses, so a merchant testing on a laptop needs a tunnel. A CLI that forwards events, like Stripe's, could come later.
- **Smaller things.** Updating metadata after creation; a `cancel_url` on hosted sessions if shops ask; a link where the customer chooses the amount; sending the buyer to a URL after a link is paid; custom checkout domains, as a mapping from host to account that changes no URL or id.
- **Products** as their own area that calls payments. A link or session keeps a snapshot of its line items, so changing a product never changes an old payment.
- **Billing** as its own area: plans, subscriptions, invoices and dunning, calling payments and reacting to its events. Invoices in Saudi Arabia must be ZATCA-compliant, so issuing them stays with Zoho or a properly integrated billing module.
