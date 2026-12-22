# Payments core v1

Status: approved for v0.1, December 2026. New ideas go to section 10, not into v1. When the code proves this document wrong, the document is fixed in the same commit as the code.

Scope: the `payments` bounded context in khazina, for the v0.1 release.

In short: a customer pays through a hosted checkout page; Fidraq talks to the merchant's own bank gateway and never holds money. Each payment has one try at a time, and Fidraq writes down "money may be moving" before asking the bank to charge, so even if a call times out or the server crashes, it can always find out what happened and never charges twice. Everything provider-specific stays inside one adapter per gateway, so adding a new provider doesn't touch the core.

## 1. Context

Fidraq is open-source payment software that sits on top of the merchant's own bank gateway (MPGS today). The bank settles money directly to the merchant; Fidraq never holds funds.

The first version of the payments code grew around invoices and around MPGS's 3-D Secure steps. Three problems came out of that:

- Invoices lived inside payments, mixing billing concerns into the money flow.
- The service's public methods were MPGS's steps (`PrepareCardAuthentication`, `AuthenticateCardholder`, ...), so every new provider would force a rewrite.
- Payment logic read the log of gateway calls to find out where a payment was.

This document describes the redesigned core: the data model, the flows, the interfaces, and the decisions behind them.

## 2. Goals and non-goals

Goals for v1:

- One-time payments by card, through a hosted checkout.
- Checkout sessions, also shared as one-time payment requests, and reusable payment links.
- No double charge, ever, including on timeouts, retries, double clicks and races.
- A reconcile job that resolves payments whose outcome is unknown.
- A model where adding a provider (Apple Pay, STC Pay, Benefit, CyberSource, ...) means writing a gateway adapter, not changing the core.

Non-goals for v1 (the core is designed so they are additive later):

- Saved cards, mandates and recurring charges.
- Refunds and voids. Until then merchants use their bank's portal; Fidraq does not see those, so a refunded or voided payment still shows as succeeded.
- Billing (invoices, subscriptions) and integrations such as Zoho.
- Restricted API keys and key rolling. v0.1 has full-access secret keys only (6.4.2); public docs and the promise not to break the API come with slice 8.5.
- Routing between several gateways.
- Payment links with a limited number of payments (section 10).
- Emails: receipts for customers and "you were paid" notifications for merchants (section 10). Until then the merchant sees payments, and who paid them (5.3), in the dashboard.

## 3. Vocabulary

| Term | Meaning |
|---|---|
| Account | One merchant business. Has a test and a live environment (`test`, `live`); test never moves real money. |
| Gateway | The merchant's account at a provider (e.g. their MPGS merchant id and credentials). One row in `gateways`. |
| Gateway adapter | Our code for a type of gateway (`mpgs`). `gateways.type` says which adapter handles a gateway. Two banks' MPGS accounts are two gateways and one adapter. |
| Payment intent | What is owed: amount, currency, description, the caller's `external_id`. Paid at most once. |
| Payment attempt | One try to pay an intent with one payment method on one gateway. |
| Gateway request | A log entry for one HTTP call we made to a gateway. |
| Checkout session | The hosted page for one intent: URL, expiry, status. What the customer sees. |
| Payment link | A long-lived, shareable link. Each visit that clicks "Pay" opens a new checkout session. |

## 4. Data model

```
accounts ─ gateways
payment_links ──▶ checkout_sessions ──▶ payment_intents
                                           └─▶ payment_attempts

gateway_requests (log) ──▶ gateways, and when there is one, payment_intents and payment_attempts
```

Every table carries `account_id` and `environment`, and every foreign key between them includes both, so the database itself makes it impossible to mix accounts or to mix test with live.

**Schemas per area.** Each area owns a Postgres schema and nothing in `public`: `identity` holds organizations, accounts, users, sessions and members; `payments` holds everything above; River has its own `river` schema. Each area has its own migrations, its own queries and its own sqlc config (`internal/identity/store`, `internal/payments/store`), and its sqlc only sees its own migrations, so a payments query that names `organization_members` does not compile. The one link across the wall is a foreign key from payments to `identity.accounts(id)`, so an account cannot vanish under its payments. `khazina migrate` runs identity, then payments, each with `search_path` set to its own schema and its own `schema_migrations` table, then River's own migrations into `river`; the server's pool uses `search_path = identity, payments`. Tests clone a fresh database per test from a migrated template (`CREATE DATABASE ... TEMPLATE`), named by a hash of every area's migrations and River's, so tests never share rows and never re-run migrations.

Enums (Postgres `ENUM`) are used for statuses and fixed types, because these lists only grow and sqlc generates Go types from them: `environment`, `organization_role`, `gateway_type`, `payment_intent_status`, `payment_intent_cancellation_reason`, `checkout_session_status`, `payment_method_type`, `payment_attempt_status`, `payment_attempt_cancellation_reason`, `authentication_method`, `authentication_status`. Open lists stay `VARCHAR`: `currency` (owned by the Go money package), failure codes.

### Payment attempt statuses

Provider-neutral:

| Status | Meaning |
|---|---|
| `created` | The attempt exists; nothing sent yet. |
| `requires_action` | The customer must do something; `next_action` says what. |
| `processing` | Waiting on the provider. |
| `capturing` | Money is moving. |
| `succeeded` | Paid. |
| `failed` | Declined or errored; nothing was charged. |
| `expired` | Time ran out. |
| `canceled` | A decision made it unnecessary; `cancellation_reason` says which. |

The adapter's own step (for MPGS, "waiting for the authentication result") lives in `gateway_data`, not in this enum.

`expired` is the clock (the customer left), `canceled` is a decision, and a gateway call timing out is not an attempt status at all: during capture the attempt simply stays `capturing` until reconcile finds out (5.2). A canceled attempt always has a `cancellation_reason`, enforced by a check constraint:

| Reason | Who decided |
|---|---|
| `merchant_canceled` | The merchant, billing or the API canceled the session or intent. |
| `customer_canceled` | The customer chose to stop, switch method, or take over from another tab or device (5.4). |

`payment_method_type` (`card`, `apple_pay`) is the kind of method an attempt uses. The name `payment_method` is kept free for the saved cards and wallets that come later (a `payment_methods` table, and a `payment_method_id` on attempts saying which one was used).

### Payment intent statuses

The intent mostly follows its attempts; `transition` updates it in the same transaction as the attempt. The only direct moves are canceling it (by the merchant) and expiring it (when its session expires).

| Status | When |
|---|---|
| `requires_payment_method` | No attempt yet, or the last one failed, expired or was canceled. |
| `requires_action` | An attempt is waiting on the customer. |
| `processing` | An attempt is created, processing or capturing. |
| `succeeded` | An attempt succeeded. |
| `canceled` | It will never be paid; `cancellation_reason` says why. |

A canceled intent always has a `cancellation_reason`, enforced by a check constraint. It is stored, not inferred from the attempts:

| Reason | Who decided |
|---|---|
| `merchant_canceled` | The merchant, billing or the API canceled it. |
| `expired` | Its checkout session expired unpaid. The system decided, on the clock, as Stripe's internally generated `expired` reason ([PaymentIntent](https://docs.stripe.com/api/payment_intents/object)). |

### JSON fields on attempts

- `gateway_data`: the adapter's private state between steps, versioned with `"v"`. For MPGS it holds the card-form session id and the challenge MPGS returned (ACS URL and `creq`), because reading a pending authentication back gives no challenge data (confirmed on the sandbox), so a second `Continue` before the customer answers can still show the challenge; ids we can recompute (5.2) are not stored. This is the Memento pattern: the adapter writes and reads it, the core stores and returns it as `json.RawMessage` without looking inside. Rules: anything the core needs comes out as an explicit field instead; no card data or credentials ever go in it; an unknown `v` is a loud error, never a guess.
- `next_action`: what the customer must do now, saved so a reload or a custom UI can show it again. Set when the attempt enters `requires_action`, cleared when it leaves. Like `payment_method_details`, it is a tagged union: the one field that is set is the type, with no separate `type` field, matching a protobuf `oneof`. In Go it is a struct of optional pointers with a `Validate()` (exactly one set, an absolute https URL) and a `Kind()` helper. The kinds describe how the page shows the customer the next screen, not which gateway asked for it. v0.1 has two:

  ```json
  {"form_post": {"url": "https://bank.example/acs", "fields": {"creq": "eyJ..."}}}
  {"redirect": {"url": "https://hooks.gateway.example/3ds/abc"}}
  ```

  `form_post` means "post these fields to this URL in a frame": the page builds a hidden form and submits it into an iframe. MPGS gives the issuer's challenge page (the bank's Access Control Server) and the EMV challenge request, so `url` is the ACS URL and `fields` is `{"creq": ...}` ([Authenticate Payer](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Authenticate%20Payer.html), `authentication.redirect.customizedHtml.3ds2.acsUrl` and `.cReq`). Cybersource's step-up is the same kind: `stepUpUrl` with a `JWT` field ([step-up iframe](https://developer.cybersource.com/docs/cybs/en-us/payer-authentication/developer/all/rest/payer-auth/pa2-ccdc-stepup-frame-intro.html)). `redirect` means "open this URL", in an iframe or as a full-page redirect, with nothing to post: Stripe's `redirect_to_url` ([3DS flow](https://docs.stripe.com/payments/3d-secure/authentication-flow)) and Checkout.com's `_links.redirect` ([Payments API](https://www.checkout.com/docs/payments/accept-payments/accept-a-payment-using-the-payments-api)) are this kind, and so are Benefit and KNET later. MPGS's ready-made `authentication.redirect.html` snippet is not stored: it does the same as the form post, and one way to render keeps every client simple. Payloads only a gateway's own SDK can read (Stripe's `use_stripe_sdk`) are never used; adapters ask for the redirect form instead.

  Later kinds are additive: `collect_device_data` (a hidden iframe form post before authentication: the 3DS Method HTML [Initiate Authentication](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Initiate%20Authentication.html) returns, which v0.1 does not render, and Cybersource's [device data collection](https://developer.cybersource.com/docs/cybs/en-us/payer-authentication/developer/all/rest/payer-auth/pa2-ccdc-ddc-intro.html), which it requires), `enter_otp` (STC Pay).
- `payment_method_details`: what we show, normalized by the adapter. A typed tagged union shared by everyone: exactly one branch is set, matching `payment_method_type` (`{"card": {"brand", "local_brand", "last4", "exp_month", "exp_year", "funding", "country"}}`, later `{"apple_pay": {...}}`). In the protos it becomes a `oneof`. `local_brand` is a domestic network on a co-badged card (`mada`), so the checkout and dashboard can show its logo; MPGS reports it in the session as `localBrand` (`MADA_MASTERCARD`, `MADA_VISA`). `brand` is the gateway's global brand in lower case (`mastercard`, `visa`, `amex`); every mada local brand becomes `mada`; `funding` is `credit`, `debit` or `charge`, empty when unknown. `country` is the issuer's country as MPGS gives it, ISO 3166 alpha-3 (`BHR`, `SAU`), which MPGS returns only in the PAY answer (`sourceOfFunds.provided.card.issuerCountryCode`), not in the session, so it is filled in when the capture returns. A step's `PaymentMethodDetails` replaces the stored value whole, so an adapter always returns the full details it knows, never only the new field: MPGS's PAY answer carries the whole card again, so the MPGS adapter builds the full details from it.

Naming: columns of the `gateways` table are not prefixed (`gateways.type`, `gateways.name`); columns elsewhere that refer to a gateway are (`gateway_id`, `gateway_data`).

### Rules the database enforces

- At most one active attempt per intent (`created`, `requires_action`, `processing` or `capturing`): an intent has one try at a time (`idx_payment_attempts_one_active_per_intent`).
- At most one attempt per intent can be `capturing` or `succeeded` (`idx_payment_attempts_one_capture_per_intent`). With one active attempt this already follows, but it stays as a cheap safety net against double charges.
- Each currency goes through at most one gateway per account and environment (`gateway_routes`, keyed by account, environment and currency), and only to a verified gateway of that account and environment that is not deleted. Postgres has no foreign key with a condition, so `gateways` has a generated column `routable` (`capabilities_checked_at IS NOT NULL AND deleted_at IS NULL`) and a route carries `gateway_routable`, always `true` (a check), in its foreign key `gateway_routes_to_routable_gateway` onto `(id, account_id, environment, routable)`. A route to an unverified gateway, to another account's or environment's gateway, or to a deleted one is refused, and so is deleting a gateway that still has routes. Activating a gateway moves its currencies to it in the same transaction, so switching gateways never leaves a gap where payments stop.
- Currencies are three uppercase letters, and the Go money package decides which ones are real (5.14).
- An attempt has no amount of its own: it always charges its intent's amount and currency, so the two can never disagree.
- Amounts are positive; `succeeded`, `canceled` and `complete` require their timestamps, and an attempt that is `capturing` or `succeeded` has `capturing_at`.
- Idempotency keys (6.4) are unique per account and environment, a kept key is printable ASCII and expires after it is made.
- A gateway request with an attempt also has that attempt's intent (a check and a composite foreign key).

Every check and foreign key has a name (`payment_attempts_capturing_at`, `gateway_routes_to_routable_gateway`, ...). The tests in `internal/payments/store/rules_test.go` try to break each rule and assert on the constraint's name, so a test cannot pass because some other rule refused the row.

One rule is enforced in code, not by a constraint: an intent takes at most 10 attempts (5.11). They are counted under the intent's row lock when an attempt is inserted (6.3).

### Indexes

- `payment_intents (account_id, environment, created_at DESC)` serves the dashboard's payments list. On 200,000 rows it ran in 0.1 ms instead of 9.8 ms without it.
- `payment_intents (account_id, environment, status, created_at DESC)` serves the same list filtered by status. The dashboard opens on succeeded payments, because every click on a link leaves an unpaid intent behind; the other statuses are a filter away.
- `payment_attempts (capturing_at) WHERE status = 'capturing'` serves the reconcile job. It only holds attempts that are capturing right now, so it stays tiny. The clock is `capturing_at`, set once when the attempt enters `capturing`, not `updated_at`, which any later write would reset.
- `payment_intents (account_id, environment, external_id)` finds a payment by the caller's reference. It is not unique: one order may need several intents (a canceled one, then a new one). Merchants avoid duplicates with an `idempotency_key` on create (6.4).
- `gateway_requests (payment_intent_id, started_at)` and `(gateway_id, started_at)` serve the payment timeline and the gateway's own history.

## 5. Flows

### 5.1 Card payment

```mermaid
sequenceDiagram
    participant B as Browser
    participant F as Fidraq
    participant M as MPGS
    participant I as Card issuer

    B->>F: GET /c/cs_x (CheckoutSessionService.Get)
    F-->>B: Checkout page, no gateway call
    B->>F: PrepareMethod (card), from the page's script
    F->>M: Create Session (adapter.Prepare)
    F-->>B: MPGS session id, the script mounts the hosted fields
    B->>M: Card details, typed into hosted fields
    B->>F: CreateAttempt (intent id, card token, browser details, idempotency key)
    F->>M: Retrieve session (brand, last 4)
    Note over F: insert attempt (created)
    F->>M: INITIATE_AUTHENTICATION, AUTHENTICATE_PAYER (adapter.Start)
    F-->>B: requires_action: 3-D Secure challenge
    B->>I: Challenge
    I-->>B: Done
    B->>F: POST return URL (through MPGS), runs ContinueAttempt (attempt id)
    F->>M: Retrieve the authentication result (adapter.Continue)
    Note over F: transition to capturing, committed before the call
    F->>M: PAY, transaction capture (adapter.Capture)
    M-->>F: Approved
    Note over F: transition to succeeded: intent succeeded, session complete
    F-->>B: Paid
```

1. `GET /c/cs_x`. `CheckoutSessionService.Get` returns the checkout view: merchant name, amount, description, and the methods to offer. Methods come from the capabilities (stored in `gateways.capabilities`) of the gateway the session's currency is routed to (6.10). The GET itself never calls the gateway, so link previews (WhatsApp and other apps fetch `/c/cs_...` when a payment request is shared) and crawlers cost nothing. The page's script then calls `CheckoutSessionService.PrepareMethod` for each method, and the adapter's `Prepare` returns what the page needs to render it (for cards: an MPGS session id and the hosted fields script URL). The MPGS call is logged in `gateway_requests`, tagged with the intent. The page renders the card form and the Apple Pay button. No attempt exists.
2. The customer types the card into MPGS hosted fields (card data goes to MPGS, never to us) and clicks Pay, which calls `CreateAttempt` with the intent id, the card token (for MPGS, the session id), the browser details 3-D Secure needs (screen size, color depth, language, time zone), and an idempotency key. `PaymentIntentService.CreateAttempt`:
   - looks up the idempotency key first: a repeated key returns the stored attempt (6.4), so a double click never reaches the checks below and never sees `ErrConflict`;
   - checks the session is open and the intent is not paid;
   - checks the token with the gateway (`adapter.Inspect`; for MPGS, retrieve the session): it belongs to this merchant and holds card details (brand, last 4 → `payment_method_details`). An invalid token is refused here, before any attempt exists;
   - inserts the attempt (`created`) in one transaction that locks the intent and checks again, because the gateway call above took time and the intent may have been canceled or paid meanwhile: the session is still open, the intent is still payable, no other attempt is active, and fewer than 10 attempts exist (5.11). The amount comes from the intent, never the browser;
   - calls `adapter.Start(attempt)`: MPGS `INITIATE_AUTHENTICATION`, then `AUTHENTICATE_PAYER` with the browser details, two calls in a row (HTTP calls logged automatically, tagged with the attempt);
   - applies the returned step through `transition`: `gateway_data`, `payment_method_details`, and `requires_action` with `next_action` = 3-D Secure challenge. With frictionless 3-D Secure there is no challenge: the step is `capturing` with the authentication result, and `CreateAttempt` goes on to capture itself. When the gateway cannot give the result yet, the step is `processing` and the page calls `ContinueAttempt`.
3. The browser renders the challenge. When the customer finishes, the bank's page posts back (through MPGS) to our return URL, which we give MPGS as `authentication.redirectResponseUrl`: `POST {CHECKOUT_URL}/c/cs_x/attempts/att_y/return`. The endpoint needs no other authentication: it only triggers a fresh read of the result from the gateway, so a forged call cannot change any outcome (5.10). It replies with a tiny page that tells the checkout to refresh the attempt. `PaymentIntentService.ContinueAttempt` → `adapter.Continue` (reads the authentication result) → `transition`: straight to `capturing` when the result says authenticated, `processing` while it is not known yet, `failed` when the customer did not pass.
4. Still inside `ContinueAttempt`, once authentication succeeded (no extra browser round trip): the move to `capturing` is committed before the call (under the locks in 6.3); `adapter.Capture`: MPGS `PAY` with the deterministic transaction id `capture`; `transition` → `succeeded`: intent succeeded, session complete.

### 5.2 Unknown capture

```mermaid
sequenceDiagram
    participant F as Fidraq
    participant M as MPGS
    participant R as Reconcile job

    Note over F: attempt committed as capturing
    F->>M: PAY, transaction capture (adapter.Capture)
    M--xF: timeout, no response
    Note over F: attempt stays capturing, customer sees "We're confirming your payment"
    R->>M: Retrieve Transaction, order = attempt id, transaction capture (adapter.Status)
    M-->>R: found and approved, found and declined, or not found
    Note over R: transition to succeeded, or failed (not found for 10 minutes: processing_error)
```

The PAY call times out. Its request row has no response (`http_status` NULL, `error` set); the attempt stays `capturing`, because it was committed as `capturing` before the call. The customer sees "We're confirming your payment". The one-capture index blocks any other attempt from capturing.

The reconcile job (River, every minute) finds attempts whose `capturing_at` is over a minute old, asks the adapter (`Status`), which finds the payment from the attempt alone, and transitions to `succeeded` or `failed`. If the gateway cannot answer, the attempt stays `capturing` and the job retries with backoff. The move to `capturing` also schedules, in the same transaction, a check an hour later that alerts a person (`capture_unresolved`) if the attempt is still `capturing` then.

No response before capture (preparing or authenticating) moves no money, so the attempt becomes `failed` and the customer can try again.

The rule that makes this work: **an adapter must be able to reconcile from the attempt alone**, without anything saved before the call.

- MPGS: we choose the ids, so they are deterministic and nothing is saved before the call. The order id is the attempt id, written as its plain UUID (36 characters, only hex digits and hyphens) and not as the `att_` form, whose mixed case we have not checked MPGS keeps apart; inside that order the authentication transaction is `auth` (both authentication calls share it) and the payment is `capture`. MPGS only requires ids to be unique within an order ([Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html): "Each transaction on the order must have a unique id that identifies that transaction", 1 to 40 characters). Reconcile reads the payment with [Retrieve Transaction](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Retrieve%20Transaction.html) (`GET .../order/{orderid}/transaction/{transactionid}`), whose response includes `order.status` and `transaction.type`.
- We never send the same transaction id twice. MPGS's docs do not say what happens if an id is reused, so the design does not depend on it. MPGS also says a failed operation needs a new id for any retry ([Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html): "If you attempt an operation and it fails ..., then you need a new id for each retry"). We never retry inside an attempt: a failed capture fails the attempt, and the customer's next try is a new attempt, which is a new order with fresh ids. After a timeout, reconcile only reads; it never resends.
- Gateways that assign their own ids: we send the attempt id as their merchant reference (CyberSource: `clientReferenceInformation.code`, verified), and reconcile searches by it.
- The merchant needs this id too. Refunds and voids happen in the bank's portal in v0.1, so each attempt carries it as `gateway_reference` (stored on the attempt when it is created, since we choose it), and the payment's page in the dashboard shows the one of the attempt that succeeded, ready to copy and search there, next to a note that refunds are made in the bank's portal for now. The API returns it too, so a merchant's server can match the bank's reports. So that the bank's own reports can be matched the other way, the adapter also sends the intent's `external_id`, when there is one, as MPGS's `order.reference`. MPGS accepts at most 40 characters there (confirmed on the sandbox: "must be less than 41"), so an `external_id` longer than that is left out, never cut.

### 5.3 Payment requests and links

A one-time payment request is a checkout session the merchant creates in the dashboard, with a longer expiry if needed, and shares as `/c/cs_...` (for example on WhatsApp). A session has one intent and an intent is paid at most once (section 4), so a request opened by two people is still paid once: they are two tabs on one session (5.4).

A payment link is reusable. `GET /l/plink_x` shows a page with a short form and a Pay button, and creates nothing (link previews in WhatsApp and other apps must not create sessions). `POST` creates a fresh session and its intent and redirects to `/c/cs_...`. Every customer gets their own session, so links take no part in the money rules and `transition` never touches them.

Who paid: a link paid fifty times would otherwise be fifty identical rows. The link page asks for the customer's name and phone number (required) and email (optional), and `Open` saves them on the session (`customer_name`, `customer_phone`, `customer_email`). When the merchant creates the session (a payment request in the dashboard, or the API later), they may fill any of them in, and those are locked: the page shows them read-only and the customer fills in only what was left empty, as Stripe does with a Checkout Session's `customer_email`. On a reusable link nobody vouches for what the customer types, so it is a label for the dashboard, not an identity; a merchant matching payments to their own orders or customers uses `external_id`. The dashboard shows them in the payments list and on the payment's page.

What the customer types travels with each attempt (`CreateAttempt`'s `customer`) and is stored on the attempt (`customer_name`, `customer_phone`, `customer_email`), never written back to the session, so the session keeps only what the merchant locked. The intent's `Payer` is the session's locked fields with the gaps filled from its latest attempt; the checkout view returns both, the locked fields (`customer`) and what was last entered (`entered`), so a reload refills the form. Descriptions may span several lines; every other text field is one line of plain text, and control and bidirectional-override characters are refused everywhere, so a description cannot disguise itself on the page or in the dashboard.

Creating a session, a payment request or a link is refused when no gateway takes payments in that environment (`ErrConflict`, `NO_ACTIVE_GATEWAY`) or when no gateway takes the currency (`ErrInvalid`, `CURRENCY_NOT_ACCEPTED`), and so is opening a link. Otherwise the customer would land on a page with nothing to pay with. The payer opening such a link is told the shop cannot take card payments at the moment, never what the merchant should set up.

### 5.4 Two tabs on one session

An intent has one active attempt at a time. When tab B opens the session while tab A's attempt is active, it shows that attempt's screen and "A payment for this is already in progress" (tab A may be another person's phone), with two choices:

- Wait: the page follows the session and shows the result when A's attempt ends.
- Pay here instead: A's attempt is canceled (`customer_canceled`), then B starts its own. Refused while A's attempt is `capturing`, because money is moving; B shows "Confirming your payment..." until it resolves.

If both tabs click Pay at the same moment, the database lets one attempt win; the other `CreateAttempt` gets `ErrConflict` carrying the active attempt, and that tab shows the same screen.

Pay here instead is `CreateAttempt` with `take_over_attempt_id` set to the attempt it replaces, so the cancel and the insert are one call and one transaction (6.3). Naming the attempt means a tab can only take over the attempt it saw: if that one already ended and another started, the call is refused with the new active attempt instead of canceling it blindly.

Whoever holds the session URL can take over, so someone with a shared URL could keep interrupting another person's attempt. That is griefing, not a way to move money wrongly (5.10); session URLs are meant for one payer.

### 5.5 Canceling

The merchant (dashboard, API, billing) cancels intents and sessions, never single attempts. Canceling an intent cancels its open attempts in the same transaction, with reason `merchant_canceled`.

Every intent has one owner, and only the owner ends it. An intent created by a checkout session belongs to the session: canceling it directly is refused (`ErrConflict`, "cancel the checkout session instead"), and canceling the session cancels its intent. This is Stripe's rule: "You can't confirm or cancel the PaymentIntent for a Checkout Session. To cancel, expire the Checkout Session instead" ([Checkout Session](https://docs.stripe.com/api/checkout/sessions/object)). An intent created on its own belongs to the merchant, has no clock and stays open until the merchant cancels it.

Canceling is refused while an attempt is `capturing` or after one `succeeded`: a payment that is moving or paid cannot be canceled, only refunded (later). Cancel and capture both lock the intent row, so exactly one of them wins; a caller like billing reads the answer instead of guessing.

### 5.6 Expiry

- Attempts expire 15 minutes after creation, or when their session expires if that is sooner (`expires_at`). The expiry jobs (6.11) move open ones (`created`, `requires_action`, `processing`) to `expired`. The services also check `expires_at` on every call, so an attempt past its time is refused even before the job runs. Nobody resets anything by hand.
- An attempt still `created` two minutes after it was inserted is `failed` with `processing_error` by the expiry jobs. `Start` is two gateway calls with a 30-second timeout each, so a live one has ended by then; an attempt still `created` means the server died in the middle. Nothing would ever resume it, and it would block the intent until it expired. An adapter never sends a money call before capture (6.2), so failing it is safe. A `Start` that answers late finds the attempt final and is ignored, unless it says the payment went through: then it alerts (`capture_after_end`, 6.3) so a person refunds it.
- Sessions expire after 24 hours by default. A session opened from a link expires at the earlier of 24 hours and the link's `expires_at`. The merchant may set `expires_in` from 15 minutes (one attempt's life) to 30 days, for example a payment request that waits a week.
- Expiry is also applied when a session is read: getting or listing sessions or intents, and the checkout's `View`, move an open session past its `expires_at` to `expired` (with its intent and open attempts) in the same locked transaction the job uses, so nobody sees an open session that is already over, whether or not the job has run.
- When a session expires unpaid, its expiry job moves it to `expired`, cancels its intent with reason `expired`, and expires its open attempts. An attempt that is `capturing` is left to the reconcile job.
- A link refuses new sessions once it is inactive or past its `expires_at`.

### 5.7 Apple Pay

- The button is shown when the device supports Apple Pay and the gateway can take it. No attempt exists.
- When the customer taps it, Apple asks for merchant validation. The browser asks our server, which calls Apple with the merchant identity certificate. The certificate never leaves the server.
- After Face ID or Touch ID, the browser receives the payment token and sends it to our server. That creates the attempt (`payment_method_type = apple_pay`, `authentication_method = device`), and the server sends the token to MPGS.
- The browser talks to our server for everything. The only data that goes straight to MPGS is card numbers typed into hosted fields.
- The payment token travels in the body of our request to MPGS, so the MPGS adapter's body redaction (6.2) ships in the same release: the token is never written to `gateway_requests`.

### 5.8 Other outcomes

| Scenario | What happens |
|---|---|
| Card declined | The adapter returns a declined step; the attempt `failed` with a stable `failure_code` and the gateway's own code in `gateway_failure_code`; the gateway's full answer is in the request log. The intent goes back to `requires_payment_method`; the customer can try again with a new attempt. |
| Frictionless 3-D Secure (the bank approves without a challenge) | No `requires_action`: the attempt goes from `processing` straight to `capturing`. |
| Customer fails or cancels the OTP | `authentication_status = failed`, the attempt `failed`. The customer can try another card. |
| Customer closes the tab during 3DS | The attempt expires after 15 minutes (5.6). |
| Customer comes back from the bank after the attempt expired | `ContinueAttempt` refuses it; the page shows the session again so they can retry. |
| Double click on Pay, or a network retry | The same idempotency key returns the same attempt. |
| Session opened after it was paid | The page shows "Paid". No form, no attempt. |
| Session expired or canceled when opened | The page explains it; no form. For a link, opening the link again creates a fresh session. |
| Link inactive or expired | `GET /l/...` shows why and offers no Pay button. |
| Merchant cancels while the customer is on the page | Allowed before capture: the next step is refused and the page shows the session as canceled. Refused during or after capture (5.5). |
| The gateway is down while preparing | `PrepareMethod` fails; that method is shown as unavailable; nothing is created. |
| The intent already has 10 attempts | `CreateAttempt` is refused (`ErrRateLimited`); the page says to ask the merchant for a new link (5.11). |
| The server dies in the middle of `Start` | The attempt is left `created` and is failed two minutes after it was inserted (5.6); the customer can try again. |
| The gateway is down during authentication | The call gets no response or an error; no money can move before capture, so the attempt `failed` and the customer can retry. |
| The gateway is down during capture | 5.2: the attempt stays `capturing`, reconcile decides. |
| Customer tries a second method after the first failed | A new attempt with the new `payment_method_type`; attempts never change type. |
| Customer tries again with a card after a failed attempt | The checkout prepares a fresh MPGS session and the customer enters the card again. MPGS's [Create Session](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Session%3a%20Create%20Session.html) docs describe a session as temporary storage for request fields but do not say whether it can be reused across orders. On the sandbox a session reused for a second order authenticates but its PAY is refused, because the card's security code is gone after the first use ("A CSC value is required"). So we never reuse one. Custom UIs do the same by calling Prepare again. |

### 5.9 What the client shows

Any client, our hosted checkout or a merchant's own UI, builds on the same contract: every attempt status has a screen and a way forward.

| Attempt | The customer sees | The customer can |
|---|---|---|
| none yet | the card form and the Apple Pay button | pay |
| `created` | "Verifying your card..." | wait; it moves on or fails within two minutes (5.6) |
| `processing` | "Verifying your card..." | wait, or cancel (`customer_canceled`), so a gateway that keeps answering "check later" cannot hold the customer for 15 minutes |
| `requires_action` | the bank's challenge from `next_action` | complete it, or cancel (the attempt becomes `canceled` with `customer_canceled`) |
| `capturing` | "Confirming your payment...", with no cancel button | wait |
| `succeeded` | the success screen | nothing more |
| `failed` | a message from `failure_code` ("Card declined", "Not enough funds") | try again: a fresh card form and a new attempt |
| `expired`, `canceled` | "This attempt ended" | try again |

A `complete` session shows "Paid"; an `expired` or `canceled` session explains why and shows no form.

- While the attempt is `created`, `processing`, `requires_action` or `capturing`, the page polls `GetAttempt` every two seconds and switches screens when the status changes. While the attempt is `processing`, it also calls `ContinueAttempt` at most every 5 seconds, so a "check later" answer from the gateway is read again (6.8). `GetAttempt` only reads our database; `ContinueAttempt` asks the gateway. Streaming can replace polling later.
- Creating an attempt is refused while another attempt on the intent is active, unless the customer takes over (5.4). Nothing is canceled automatically. `customer_canceled` is set only when a client cancels: the cancel button, switching method in the same tab (cancel the current attempt, then start the new one), or taking over. A closed tab's attempt simply expires.
- The page always shows the intent's active attempt: the element reads it from `GetCheckout`, so any tab, reload or other device opens straight on its screen (a challenge reopens its modal, a capture shows the confirming screen), and the card form appears only when none is active. Opening never creates an attempt; only Pay does. Nothing about an attempt goes in the URL.
- If a saved challenge cannot be shown again (the bank may refuse a second open), the page offers to start again: cancel the attempt and start a new one with a fresh challenge. A challenge shown again after a reload has a Start again button; one opened by this page load does not. On the Credimax sandbox a saved challenge opened a second time in a new tab worked, and completing it there authenticated the payment. The sandbox's emulator is not a real bank (MPGS: the test cards "do not replicate the behavior of Access Control Servers"), so the fallback stays.
- A challenge left alone may never answer. On the Credimax sandbox a challenge left untouched for 12 minutes sent nothing back, and MPGS still reported `AUTHENTICATION_PENDING`. So the design does not wait for the bank: the challenge screen always has its cancel button, and an attempt nobody finishes expires after 15 minutes (5.6), freeing the intent for a new try.

### 5.10 Who can act on a session

Every session has a client secret, `cs_..._secret_...`, as Stripe's Checkout Sessions do. It is the only key to the checkout API (`fidraq.checkout.v1`): the bare session id opens nothing, because merchants log ids and pass them around. The secret is never stored. It is the session id plus an HMAC-SHA256 of it, keyed by a key derived from `ENCRYPTION_KEY` with HKDF (purpose "fidraq checkout client secrets"), compared in constant time, so it can be checked and handed out again without a database column, and a key change turns every secret off at once. One session's secret never reaches another session.

Whoever holds the secret can see the merchant, amount and description, pay, see a 3-D Secure challenge without being able to pass it, trigger a continue (which only re-reads the result from the gateway) or take over an in-progress attempt that is not capturing (minor griefing; the customer retries). None of this can move money wrongly: the gateway and the database decide every outcome.

- A hosted session's secret is in its page (`/c/cs_...`), so the URL is still the key there, as with Stripe Checkout. The API never returns it for hosted sessions.
- An embedded or elements session's secret is returned by `CreateCheckoutSession` to the merchant's server, which puts it in its own page for fidraq.js. It never goes in a URL.
- Browsers may call the checkout API only from the checkout's own origin (`CHECKOUT_URL`); any other `Origin` is `PERMISSION_DENIED` with `ORIGIN_NOT_ALLOWED`, even a registered domain's. A merchant's page never calls the API: fidraq.js talks to our element frame, and the frame calls the API (5.13). Calls without an `Origin` (servers, curl) work, like any API client holding a secret.

Attempts are not tied to the browser that started them. The 3-D Secure return happens inside the bank's iframe, where browsers often block cookies, so a cookie-bound attempt secret would break real payments. The return URL carries the session id and the attempt id instead; it only re-reads the result (5.12).

### 5.11 Limits

The checkout and the link page are open to anyone holding a URL, so v0.1 ships with limits; they are not left for the public API's launch. Without them a link is a free card-testing tool against the merchant's MID, and one script can fill the database or flood the merchant's gateway.

| Limit | Where it is enforced |
|---|---|
| 10 attempts per intent, for its whole life | In the insert transaction, under the intent's lock (5.1). Not per IP, so changing address does not get around it. |
| Opening a link (`POST /l/plink_x`): 10 a minute per IP | Checkout transport |
| `GetCheckout`, `CreateAttempt`, `PrepareMethod`, `ContinueAttempt`, opening the checkout page and the 3-D Secure return: 30 a minute per IP, and 30 a minute per session | Checkout transport |

A refused call is `ErrRateLimited` (6.9). The numbers are settings with these defaults: `CHECKOUT_CALLS_PER_MINUTE` for the checkout calls and pages, `LINK_OPENS_PER_MINUTE` for opening links. Each counter is a token bucket per key (`golang.org/x/time/rate`), refilled over a minute, and a key idle for a minute is dropped, so memory follows active users rather than every IP ever seen.

- A call is checked against its session, then its IP, and spends from both only when both allow it: a session that is over its limit does not drain its IP's budget, so one hammered session on a shared network (a mall's Wi-Fi, a mobile carrier's NAT) does not lock out the other customers behind the same address.
- IPv6 addresses are counted by their /64. One home or phone usually gets a whole /64, so counting single addresses would let one client pick a fresh address for every call.
- Each limiter tracks at most 100,000 keys. When it is full, idle keys are dropped at once; if none are idle, a new key is refused while known keys keep working. Memory stays bounded under a flood, at the price of refusing new visitors during it.
- Calls refused before the limiter (no credential, a malformed request) cost no database work: the interceptor only decodes the session id. The per-IP and per-session counters live in memory in each pod, so with several pods the real limit is a little higher; that is fine for stopping abuse, and a shared store can replace them later. The client's IP is read from the proxy header only when the request comes from a proxy listed in the `TRUSTED_PROXIES` setting; otherwise it is the connection's address.

`GetAttempt` reads one row by its primary key and is polled every two seconds, so it has no limit of its own; `CancelAttempt` only ends the customer's own attempt. `GetCheckout` is limited because reading a session can expire it (5.6), which is a locked transaction.

### 5.12 Hosted pages

The hosted checkout is server-rendered (templ) with small scripts and no build step. It is built on fidraq.js like any merchant page: the page draws the summary, the customer fields and the screens, and mounts the payment element, which calls the public checkout API (5.13).

| Route | What it does |
|---|---|
| `GET /c/{cs}` | A hosted session's page. Renders the whole first screen from `Sessions.View`: the summary, the customer fields (what the merchant fixed is read-only) and either the pay screen or a final one (paid, expired, canceled). It never calls the gateway, so link previews and crawlers cost nothing. |
| `GET /e/{cs}` | An embedded session's page, the same page made to sit inside the merchant's. It has no secret of its own and waits for fidraq.js to hand it one. |
| `GET /c/{cs}/element`, `GET /c/{cs}/challenge` | The payment element and the 3-D Secure frame (5.13). |
| `GET /v1/fidraq.js`, `GET /v1/fidraq.d.ts` | The SDK and its types (5.13). |
| `GET\|POST /c/{cs}/attempts/{att}/return` | Where the bank sends the customer after 3-D Secure. It calls `ContinueAttempt` itself and trusts nothing it was posted, then answers a tiny page that tells fidraq.js (its parent frame) the bank is done. A second return finds the attempt already decided and moves no money. If the return is over the limit or the gateway does not answer, the attempt stays `requires_action` and the checkout, told the bank is done, calls `ContinueAttempt` itself every 5 seconds until it moves on, the customer cancels or the attempt expires. The bank being done is recorded per attempt in the tab's `sessionStorage`, in two ways: the return page writes it itself (it shares the tab's storage when it loads directly in the checkout's frame or as the whole page), and the checkout writes it when the return page's message arrives (which also covers a bank that nests the return deeper, where browsers partition storage). So a reload or a return that broke out of the frame also knows the bank is done: a returned challenge is never posted to the bank again, the page shows the checking screen and keeps continuing. |
| `GET /l/{plink}` | The link page: the summary and a form (name and phone required, email optional). It creates nothing. |
| `POST /l/{plink}` | `Links.Open`, then `303` to the new `/c/cs_...`, keeping the chosen language. A bad field re-renders the form with the field's message in the customer's language. |
| `GET /assets/v1/{name}` | The script and style sheet, at one address per major version, as Stripe serves `js.stripe.com/v3`. During a rolling deploy a page from any release finds them on any pod, so a page never breaks on a missing file; in exchange compatibility runs both ways within a major version: during a rolling deploy an old page can get a new script and a new page an old one, so scripts, markup and the page's `checkout-data` JSON only ever change in ways every release of the same major version understands. They are served `no-cache` with an ETag: browsers revalidate (a 304 when nothing changed) and get a new release at once. |

- Every page answers with `Content-Security-Policy: default-src 'none'; script-src 'self' {gateway}; connect-src 'self' {gateway}; style-src 'self'; img-src 'self' data:; frame-src 'self' https:; form-action 'self' https:; frame-ancestors ...; base-uri 'none'`. `{gateway}` is the gateway's own origin, read from its stored config (`CheckoutView.ClientOrigins`) without calling it; with no usable gateway there is none. `frame-ancestors` depends on the page and the session's mode (5.13).
- `Referrer-Policy: same-origin`: the session id is in the URL and never leaves our origin, so the gateway's scripts and the bank see no referrer. `no-referrer` would be stricter but makes browsers send `Origin: null` on the page's own form, which older browsers without `Sec-Fetch-Site` (Safari before 16.4) could not prove same-origin. The link form is protected with Go's `http.CrossOriginProtection` (which trusts `Sec-Fetch-Site` first, then `Origin`) with the checkout's own origin trusted. The bank's return is a cross-site POST by design and is not checked; it only re-reads the result.
- `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `X-Frame-Options` where it agrees with `frame-ancestors` (5.13), and a `Permissions-Policy` that turns off the camera, microphone and location.
- Language: `?lang=` beats `Accept-Language`; the page links to the other language. Copy lives in `transport/checkout/pages/locales/{en,ar}.toml`; tests keep both files on the same keys and placeholders, require text for every failure code, render every page in both languages and fail on any text a page asks for that the files lack, and fail on a text nothing uses. In production a missing text is logged as an error and the page shows the key. The script has no strings of its own: the page hands it its copy as JSON.
- The script never creates a second attempt by accident. Its `idempotency_key` belongs to the exact request the server fingerprints (card token, take-over, customer details): a Pay click after an unclear failure (the network dropped, the server erred) sends the same request with the same id, so the server returns the attempt it may already have made; a changed field is a new request with a new id. Every call about an attempt goes through one guard that drops its answer, or its error, once the page has moved to another attempt (canceled, paid here, started again), and cancel disables the buttons it would race with.
- The client IP the limits and the payer's IP use comes from one place: the `ClientIP` middleware resolves it through `TRUSTED_PROXIES` and puts it, typed, in the request context, and both the pages and the Connect handlers read it from there. A request whose address cannot be read is refused, never guessed. The dashboard's calls reach khazina through two proxies, the cluster's ingress and diwan's Caddy, which forwards `/api` to `KHAZINA_URL` (Vite does the same in development). Caddy trusts `X-Forwarded-For` only from private ranges (`trusted_proxies static private_ranges`) and khazina's `TRUSTED_PROXIES` must list both diwan's pods and the ingress, because Caddy appends the ingress hop to `X-Forwarded-For`; otherwise every visitor shares the ingress's address, one per-IP email budget and one wrong-code pause.

### 5.13 UI modes and fidraq.js

A session's `ui_mode` says who draws the page, as in Stripe:

| `ui_mode` | Page | `url` | `client_secret` returned | `return_url` |
|---|---|---|---|---|
| `hosted_page` (default; the dashboard and links always use it) | Fidraq's page at `/c/cs_...` | yes | no | optional |
| `embedded_page` | Fidraq's page inside the merchant's page, at `/e/cs_...` | no | yes | required |
| `elements` | the merchant's own page; Fidraq adds only the payment element | no | yes | required |

`return_url` is where the customer lands after paying: `https`, or `http` only for `localhost`, `127.0.0.1` and `::1`, at most 2048 characters, and `{CHECKOUT_SESSION_ID}` in it is replaced by the session id. The framed modes need one, and the database refuses a framed session without one. On a hosted page it is optional: with one, the business name becomes a back link to it and the paid page sends the customer there; without one, the hosted page keeps its own paid screen. There is no separate `cancel_url`: the shop gets the session id either way and asks the API whether it is paid, open or expired, which it must do anyway, since anyone can type a return address into a browser. An optional `cancel_url` can be added later without breaking anyone. Each page answers only its own mode: `/c/` 404s for an embedded session, so an embedded session never opens as a page anyone with its id can load.

**fidraq.js.** One script at `/v1/fidraq.js`, served by the Fidraq server so it always matches its API, with TypeScript types at `/v1/fidraq.d.ts`. Both are served with `Access-Control-Allow-Origin: *`, so merchants can load them with subresource integrity.

```js
const fidraq = Fidraq({ locale: 'ar' })
const checkout = await fidraq.initCheckout({ clientSecret, appearance: { variables: { colorPrimary: '#0b6e4f' } } })
checkout.on('change', (e) => { payButton.disabled = e.status !== 'open' })
checkout.createPaymentElement().mount('#payment')
const result = await checkout.confirm({ customer: { name } })
```

`confirm` resolves to `{ type: 'success' }` or `{ type: 'error', error: { code, message, field? } }` with the message in the customer's language; on success it sends the customer to `return_url` unless asked `redirect: 'if_required'`. The element emits `ready`, `change` (`{ complete }`), `focus`, `blur`, and `loaderror` when it cannot load within 30 seconds, for example on a site that is not one of the account's payment method domains. `unmount` takes it off the page and `mount` puts it back; `destroy` removes it for good so `createPaymentElement` can make a new one. `initEmbeddedCheckout({ clientSecret })` mounts the whole checkout instead, with the same `mount`, `unmount` and `destroy`. Misuse, like a malformed client secret or mounting twice, throws a `FidraqUsageError` with a `code`; everything the customer can cause comes back as a result or a `change` event, never a throw. Appearance takes a fixed list of variables (colours, font, size, spacing, radius), never CSS, so a merchant cannot style their way into the card fields.

**The element is our iframe.** fidraq.js never runs gateway code on the merchant's page and never calls the API. It mounts an iframe from the checkout origin (`/c/cs_.../element`), hands it the secret over `postMessage` (to our origin only), and talks to it on the `fidraq.v1` channel. Inside the frame, a driver chosen by the gateway loads that gateway's own card fields. `CardConfig` is a `oneof` with one typed message per card form (`mpgs_hosted_session` today, carrying Session.js's address and the gateway session id), and fidraq.js runs the driver named after the field that is set, so a gateway can never send a form the page doesn't know; card data stays in the gateway's iframes, nested in ours. A new gateway (CyberSource, a local bank, Apple Pay through MPGS) is a new driver inside the element, and merchants change nothing. The hosted and embedded pages are built on the same element, so the hosted page is our own first merchant.

**3-D Secure** opens as a modal over the merchant's page: an overlay drawn by fidraq.js with an iframe from our origin (`/c/cs_.../challenge`) that posts the bank's form or opens its URL. The bank returns to `/c/cs_.../attempts/att_.../return` inside that frame, which tells fidraq.js, which tells the element. Escape or × cancels the attempt. Opened as a whole page (a bank that breaks out of the frame), the return page goes to `return_url`, or back to `/c/cs_...` for hosted sessions.

**Who can frame what.** Merchants register the sites that may show their checkout as payment method domains (`pmd_...`), per account and environment, through `PaymentMethodDomainService` (create, get, list, turn on and off). Names are stored the way browsers compare them: IDNA ASCII, lower case, no scheme, path, port, wildcard or IP; `localhost` only in test mode. Fidraq does not check ownership in v0.1: a domain only lets that account's own sessions be framed there, so adding someone else's site gains nothing. The same resource will carry Apple Pay and Google Pay registration later (10). The pages enforce domains with `Content-Security-Policy: frame-ancestors`:

| Page | `frame-ancestors` |
|---|---|
| hosted page | `'none'` |
| embedded page | the account's enabled domains |
| element, challenge and return frames | `'self'` for hosted sessions; `'self'` and the domains for embedded; the domains only for elements |
| link preview (`/l/preview`) | the dashboard's origin only |

`localhost` becomes `http://localhost:* https://localhost:*`; every other domain is `https://` only. With no enabled domain the list is `'none'`, and turning a domain off stops framing on the next load. `X-Frame-Options` is sent only where it can say the same thing (`DENY` for `'none'`, `SAMEORIGIN` for `'self'`).

**The link preview.** The dashboard's link editor shows the real link page from `/l/preview`, a page with no link behind it. The dashboard sends the draft (shop name, amount, currency, description, test mode) by `postMessage`; the page's script takes messages only from its parent and only from the dashboard's origin, and its form has no action and sits in a disabled fieldset, so nothing can be opened or paid through it. The dashboard frames it with `sandbox="allow-scripts"` and checks that each message comes from that frame's window; the frame's origin is opaque, so the dashboard posts with target `*`, which is safe because the draft is what the merchant is about to publish anyway and only our script runs in the frame. Because the values come only by message from the dashboard, no URL can make the checkout show a made-up shop or amount.

**Fields that help.** The element moves the customer on by itself from month to year to security code when the gateway says a field is valid, never from the number: MPGS reports 15 digits of a 16-digit card as valid, so moving on there would cut the number short. A field says what is wrong when the customer leaves it, not while they type.

### 5.14 Currencies

Any ISO 4217 currency can be charged, once a gateway that accepts it is active. The list of currencies and their minor digits (BHD 3, SAR 2, JPY 0) is ISO's own: `khazina/internal/pkg/money/iso4217.xml` is the list published by SIX, ISO's maintenance agency, and `mise run gen:currencies` turns it into a Go map (`currencies_gen.go`) and a TypeScript table for the dashboard (`diwan/src/lib/currencies.gen.ts`), so both always agree. Funds, precious metals and codes without minor digits (XAU, XDR, CLF, XXX) are not money a card can pay and are left out. `mise run update:currencies` downloads the latest list. A currency ISO withdraws stays in the generated table, marked withdrawn, so payments already stored in it still read with the right digits; it is no longer offered or chargeable (`Currency.Current`). If ISO ever changes a current currency's digits, the generator refuses, because stored minor units would then be read wrong: that needs a migration and a person. The list is code, not a table: currencies change a few times a decade, and a release is the right way to ship a change. Amounts are always stored in minor units with their currency, and parsed and shown with ISO's digits, never with what `Intl` or a gateway thinks.

The link preview gets the amount already written out with the currency's digits from the dashboard and shows it as text, so it needs no table of its own.

## 6. Interfaces

### 6.1 Services

The payments context has one Go package with several services. They share internals (`transition`, queries, gateway adapters) and use plain Go types; protobuf stays at the edge.

```go
type PaymentIntentService interface {
    Get(ctx, GetPaymentIntentRequest) (*PaymentIntent, error)
    List(ctx, ListPaymentIntentsRequest) (List[PaymentIntent], error)            // dashboard payments list
    Cancel(ctx, CancelPaymentIntentRequest) (*PaymentIntent, error)
    CreateAttempt(ctx, CreateAttemptRequest) (*CheckoutAttempt, error)           // also takes over (5.4)
    GetAttempt(ctx, GetAttemptRequest) (*CheckoutAttempt, error)                 // the checkout polls it (5.9)
    ContinueAttempt(ctx, ContinueAttemptRequest) (*CheckoutAttempt, error)
    CancelAttempt(ctx, CancelAttemptRequest) (*CheckoutAttempt, error)           // the customer's cancel button
    ListAttempts(ctx, ListAttemptsRequest) (List[Attempt], error)                // the payment timeline, newest first
    ListGatewayRequests(ctx, ListGatewayRequestsRequest) (List[GatewayRequest], error) // "Debug requests", newest first
}

type CheckoutSessionService interface {
    Create(ctx, CreateCheckoutSessionRequest) (*CheckoutSession, error) // creates the intent too
    Get(ctx, GetCheckoutSessionRequest) (*CheckoutSession, error)        // the merchant's read, with the payer and URL
    View(ctx, ViewCheckoutSessionRequest) (*CheckoutView, error)         // what the page shows, including the active attempt; never calls the gateway
    PrepareMethod(ctx, PrepareMethodRequest) (*gateway.ClientConfig, error) // adapter.Prepare for one method, called by the page's script (5.1)
    Cancel(ctx, CancelCheckoutSessionRequest) (*CheckoutSession, error)
    List(ctx, ListCheckoutSessionsRequest) (List[CheckoutSession], error) // optionally one link's sessions
}

type PaymentLinkService interface {
    Create(ctx, CreatePaymentLinkRequest) (*PaymentLink, error)
    Get(ctx, GetPaymentLinkRequest) (*PaymentLink, error)       // the dashboard
    Show(ctx, ShowPaymentLinkRequest) (*LinkPage, error)        // the link page: merchant, amount, description, whether it can be paid
    List(ctx, ListPaymentLinksRequest) (List[PaymentLink], error)
    Update(ctx, UpdatePaymentLinkRequest) (*PaymentLink, error) // expiry, active
    Open(ctx, OpenPaymentLinkRequest) (*CheckoutSession, error) // the POST from /l/plink_x, with the customer's name, phone and email (5.3)
}

// River jobs (6.11) run on the core directly; they are not doors and take no caller.
```

These are Go interfaces with plain Go request and response types, internal and free to change. The protos (6.4) are the public contract: once launched they change only by adding. Handlers map between the two in each transport's `mappers.go`. The jobs have no RPC. `GatewayService` (6.10) is a dashboard-only Connect service for now; it may join the public API later, for headless setups. Exact fields are settled while writing the protos.

In v0.1 every intent is created by a checkout session. `PaymentIntentService.Create` on its own is not exposed yet: `CreateAttempt` needs a session, so an intent without one could not be paid. It arrives with the per-intent client secret (5.10).

The customer and the merchant read a session differently. `View` is the customer's: only what the page needs, plus the active attempt. `Get` is the merchant's: the session with its URL, its intent and the payer. Each refuses the other's caller (`ErrNotFound`), so a session id never reads the merchant's view and a login never needs the page's.

`CheckoutAttempt` is an attempt as the customer may see it: status, next action, card details, failure code and what they entered. It leaves out the gateway, the authentication fields and the request log, which only the merchant's `Attempt` carries.

Every list pages by keyset on `(created_at, id)`, newest first (gateway requests on `(started_at, id)`), even short ones like an intent's attempts or an account's gateways, so adding paging later never breaks clients: a request carries a page size and an optional `Cursor` (the last row's time and id), the query fetches one row more than the size, and `List[T]` returns the items and the next cursor only when that extra row exists. No offsets, so a page never shifts when new payments arrive. The API turns the cursor into an opaque page token (6.4).

Every call has a caller. The transport turns the request's credential into a `Caller` (6.4), a closed set of types the services switch on:

```go
type Caller interface{ isCaller() }

type Customer struct{ SessionID uuid.UUID } // the checkout, holding a session
type User     struct{ UserID uuid.UUID }    // a dashboard session
type Visitor  struct{}                      // the link page, holding only a link id
type APIKey   struct{ AccountID uuid.UUID } // a merchant's server (later)
```

The interceptor puts it in the request context; services read it with `CallerFrom(ctx)`, as the dashboard's interceptor already does with the user id. A `User` is a person who may belong to several accounts; an `APIKey` belongs to one.

| Caller | May call |
|---|---|
| `Customer` | `CheckoutSessionService.View` and `PrepareMethod`, and `CreateAttempt`, `GetAttempt`, `ContinueAttempt`, `CancelAttempt` on that session's intent |
| `User`, `APIKey` | everything for their account, except the customer's calls above (a merchant has no reason to prepare a card form or pay) |
| `Visitor` | the link page: `PaymentLinkService.Show` and `Open`, by the link id in the URL |

`CancelAttempt` is the customer's button only; merchants cancel intents and sessions (5.5).

Every door method checks access once, after loading the row, in one function:

```go
func canAccess(ctx context.Context, caller Caller, row Owned) error {
    switch c := caller.(type) {
    case Customer: // the session owns this intent
    case User:     // a member of the organization that owns the row's account
    case Visitor:  // only a link's public page
    case APIKey:   // the key's account is the row's account
    default:       return ErrNotFound // a caller type added later is refused until it gets a case
    }
}
```

A row the caller may not see is `ErrNotFound`, so nothing leaks. A row the caller may see but not change is `ErrForbidden` with `ROLE_NOT_ALLOWED`. For a `User`, payments asks identity for a `Scope`: the accounts the user belongs to and their role in each. Only identity builds one. Reads filter on the accounts the scope may view (`AND account_id = ANY($account_ids)`), and writes check the permission they need on the row's account, so a removed member loses access at once. Payments never reads identity's tables; for customers and visitors it asks identity whether the session's account still exists. The core (`transition`, `capture`, adapters) never sees a caller.

### 6.2 Gateway adapter

The contract lives in `internal/payments/gateway` (6.6): `adapter.go` has the `Adapter` interface (`Prepare`, `Inspect`, `Start`, `Continue`, `Capture`, `Status`, and `Capabilities` for the gateway service in 6.10) with what it is given (`Intent`, `Attempt`, `StartInput`); `step.go` has the `Step` every call returns and its parts (status, next action, gateway data, payment method details, authentication, failure).

- The contract has its own small types (`Status`, `MethodType`, the authentication enums) and never imports the database package; the core maps them to and from the stored values. A gateway status cannot even be `canceled` or `expired`: those are never a gateway's call.
- `Prepare` renders a method before any attempt exists: the hosted fields' script URL, its integrity hash when the gateway gives one, and named parameters for the page's mount code (MPGS: `session`; Cybersource: the capture context, whose script URL and integrity hash come out of that token; Adyen: client key and environment). `Inspect` checks the token the browser sends back before an attempt is inserted, and returns the card details the gateway knows before payment (5.1). It returns `ErrInvalidToken` when the gateway can already tell the token is unknown, used up or another merchant's (for MPGS: Retrieve Session answers `INVALID_REQUEST`, or the session holds no card), so a junk token never costs one of the intent's 10 attempts. Not every gateway knows everything this early (Adyen gives only the brand before a payment), so later steps may fill in details. `StartInput` carries the card token, the browser details 3-D Secure needs and the return URL. `Continue` takes no input: after a challenge the adapter reads the result from the gateway itself. `Status` is reconcile's read; it returns `ErrTransactionNotFound` when the gateway has no record, which the 10-minute rule in 6.7 needs.
- `Step.Validate()` refuses impossible steps before the core applies one: `requires_action` without a next action, `failed` without a failure, a next action with no kind or two, a URL that is not absolute https, and any failure code, authentication method or authentication status outside the known lists, which would otherwise reach the public API.
- How a page uses all this (our hosted page, an embedded page, or elements on the merchant's own page) is the checkout's concern, not the adapter's: the calls are the same, only who mounts the `ClientConfig` and renders the `NextAction` changes.

- Adapters never touch the database. They make their HTTP calls and return a step; the service applies it through `transition`.
- Adapters are plain calls. The earlier design returned prepared commands (thunks) so the service could log each call and save its transaction id before sending. Both reasons are gone: the request recorder logs every call, and ids are deterministic or searchable (5.2).
- Before `Capture`, the service commits the attempt as `capturing`. No database transaction is ever held open across a gateway call; a 30-second call would hold row locks for 30 seconds.
- A step with status `capturing` means "ready to charge". Whichever call returned it (`Start` for frictionless 3-D Secure or Apple Pay, `Continue` after a challenge), the core runs the same internal capture: `transition` to `capturing`, then `adapter.Capture`, then `transition` to the result. An adapter never sends a money call from `Start` or `Continue`. Methods with no customer step in between, like Apple Pay, never call `Continue`.
- Only the call whose move to `capturing` won may call `Capture`. The row lock lets exactly one win, so a second return POST finds the attempt already `capturing` and only reads it.
- `Capture` runs with `context.WithoutCancel`, so a customer closing the tab never aborts a PAY in flight. A crash during the call is covered by reconcile (5.2).

**Request logging.** Logging every call is cross-cutting, so it lives in one place every call passes through: each adapter's HTTP client is wrapped in a recorder (an `http.RoundTripper`). The recorder knows nothing about Postgres; it calls a `RequestLog` interface (`Start` before sending, `Finish` after), and `dbRequestLog` is the only code that writes `gateway_requests`. The call is tagged with the account, gateway, intent and attempt, which the core puts in the request context (`gateway.WithTags`) before calling the adapter. A request without valid tags (account, gateway and environment set; an attempt only with its intent) is refused before it is sent, because it could not be logged.

The log is written synchronously and outside any transaction. The row exists before the request leaves, so a pod that dies mid-PAY still leaves "started, never finished" behind, and a rolled-back transaction cannot erase the record of a call that really happened.

Header names are always stored; values only for an allowlist (`Content-Type`, `Content-Length`, `Date`, `Retry-After`, plus what the adapter adds), and every other value reads `[redacted]`. An allowlist, not a blocklist: the MPGS API password travels in the `Authorization` header, and a new secret header from some future gateway stays hidden until someone decides it is safe. Bodies are stored as they are for now; with hosted fields they contain no full card numbers. They are stored as text, not JSONB: a gateway in trouble may answer with an HTML error page, which JSONB would reject, and that answer is the one worth keeping. Body redaction is added when an adapter needs it, for what we send and for what comes back; the adapter supplies it, because only it knows which fields of its payloads are sensitive. The first case is MPGS's Create Session answer, which carries a per-session `aes256Key` (the key for the encrypted data MPGS posts to the return URL, 6.8); the MPGS adapter stores it as `[redacted]`. Next is the Apple Pay payment token (5.7).

The log fails open: if writing a row fails, the request is still sent and the failure goes to application logs. The log is observability, never what keeps money safe; the attempt state and the deterministic ids are. Each log write has its own 2-second timeout, outside the call's own timeout, so a slow database adds at most 4 seconds to a call (start and finish) and never stops one: the call itself is never cut short by the log.

The recorder also keeps the log honest:
- Redirects are never followed. A gateway API has no reason to redirect, and following a 307 would replay a money call to another host; the 3xx answer is returned and logged as it is.
- URLs are stored without user info, and query values read `[redacted]` unless the adapter allows the parameter, for the same reason headers use an allowlist.
- Responses are read up to 1 MiB. A bigger answer is an error (`ErrResponseTooLarge`) with the first MiB kept, never a pod reading a stream into memory.
- Text Postgres cannot store (a NUL byte, invalid UTF-8) is replaced by the Unicode replacement character before writing, so a strange answer still finishes its row instead of looking like a crash.
- A request that fails before a connection exists (DNS, dial, TLS) returns `gateway.ErrNotSent`; anything after a connection is ambiguous (6.7). An untagged request is also `ErrNotSent`, since it never left.

### 6.3 Transition

One unit of work in the payments core is the only code that writes attempt, intent and session status (`khazina/internal/payments/core.go`). It runs in one database transaction, locks rows in a fixed order (intent, then session, then attempts) so two transitions can never deadlock, checks every attempt move against the table below (`moves.go`), sets the fields below, lets the intent and session follow, and writes events for what changed (6.4.3). HTTP handlers, River jobs and provider callbacks all reach it through the services.

What happens to a gateway answer depends on where the attempt is, and every rule is tested against Postgres and the fake gateway (`core_test.go`):
- Every gateway answer carries the attempt as it was when the call was made: its `version`, which every attempt `UPDATE` raises by one (`version = version + 1`), so no Go code can forget it or reset it. An answer that changes nothing writes nothing, so it never raises the version. A final answer (ready to charge, or failed) is a fact and applies to any attempt that is still open, whatever version asked; a non-final answer (a challenge, still pending) is ignored if the attempt changed meanwhile (canceled, expired, taken over, already capturing, or moved by a newer answer), so an outdated challenge never replaces newer state, and an answer for an attempt that already ended changes nothing. Only the caller that moves the attempt into `capturing` sends PAY (6.8.1).
- `Start` is claimed under the lock first (`started_at`), so a second `Start` never reaches the gateway and no gateway transaction id is ever sent twice.
- Taking over from another tab (5.4) is one transaction: cancel the other attempt and insert the new one, or neither.
- An answer for an attempt past its `expires_at` expires it instead.
- Before capture, a gateway error, an invalid step, a move the table forbids, or a "ready to charge" step that does not say how the customer was authenticated fails the attempt with `processing_error`: no money can have moved.
- A `Continue` that gets no answer (timeout, connection error) changes nothing: the attempt stays open, the caller gets `ErrGateway`, and the customer can retry or let it expire. Reading the result again is safe; only a failed `Start` fails the attempt.
- One exception: if `Start` or `Continue` ever says `succeeded`, the attempt is never failed or expired, because the gateway may really have charged. As long as the attempt is still open it moves to `capturing`, even when the answer is stale, the attempt is past its expiry, or the rest of the answer breaks the contract (its details are dropped, the status is kept), with `capture_sent_at` left empty, and alerts (`paid_before_capture`). Reconcile still asks the gateway (an adapter's `Status` must find a payment the gateway made under its own ids too), but the 10-minute not-found rule never fails such an attempt: it stays `capturing`, the one-hour alert fires, and a person decides.
- An answer that says paid for an attempt we had already ended (failed by the 10-minute rule, canceled, expired) never changes it; it alerts (`capture_after_end`) so a person refunds the second payment. A "paid" answer for an attempt that is already `capturing` or `succeeded` is our own capture showing through and changes nothing.
- During capture, an answer that cannot be read, or a status other than `succeeded` or `failed`, leaves the attempt `capturing` for reconcile; only `ErrNotSent` fails it at once.

How it is safe under concurrency: Postgres runs at its default isolation level (read committed), and `transition` takes row locks with `SELECT ... FOR UPDATE` in the fixed order above before reading the state it changes. Every path follows that order, including canceling and expiring a session: they read the session's intent id first (it never changes) and lock the intent before the session. The partial unique indexes back this up: even if two transactions raced, the database itself refuses a second capture.

Inserting an attempt goes through the same core and the same locks. It locks the intent, checks under that lock that the intent can still take an attempt (5.1), inserts the row and sets the intent to `processing`, all in one transaction. A check made before the lock is only a fast refusal, never the decision.

Time always comes from the database (`NOW()`), never from the server's clock, so expiry checks agree across all running pods. A transaction reads it once with `SELECT NOW()` (constant inside a transaction) and Go computes every timestamp and cutoff from it; expiry checks take that value as a parameter (`expires_at > $now`) instead of calling `NOW()` again. Stamps like `updated_at = NOW()` stay in SQL, since they decide nothing.

Queries are plain: `SELECT`, `INSERT`, `UPDATE` and `DELETE` with filters, joins, ordering, limits and `FOR UPDATE`, every value passed in as a parameter. No `CASE`, CTEs or computed values; every decision is Go code inside an explicit transaction, where it can be read and tested. Postgres keeps two jobs: the constraints in section 4, which only refuse impossible states and never decide, and the membership filter on dashboard queries, so no query can forget who is asking. Optional list filters (`$status IS NULL OR status = $status`) count as filters, not decisions: they choose rows, never values. One counter is the exception: `payment_attempts.version = version + 1`, because a counter Go sets by hand could be reset by a write that forgets it (6.3). Reports are the other: the dashboard's activity summary lets Postgres `count` and `sum` the rows its filters chose, grouped by `date_bin` into 15-minute UTC buckets, because sending two days of payments to Go only to add them up would not scale. These queries decide nothing and change nothing; Go places each bucket in the viewer's local hour with its own time zone database, which is exact because every time zone's offset is a multiple of 15 minutes.

Every update query sets `updated_at = NOW()` itself; there are no triggers.

No write can lose a column. The update queries for attempts, intents and sessions set every column, so a half-filled parameter struct would silently clear the rest. Three things stop that:

- Only `core.go` builds those parameters. An attempt change is an `attemptChange`, made only by `changeOf(row)`, which copies every column from the locked row; a move then changes the few it needs. `writeIntent` and `writeSession` do the same for their rows. A lint rule (forbidigo in `khazina/.golangci.yaml`) refuses the update parameter types and query methods anywhere else.
- `locked.write` refuses a change built from another row or an older version of the locked row.
- The attempt query itself has `WHERE id = $id AND version = $version`, so even a stale change that got past Go updates nothing.

Each layer is tested on its own (`TestAChangeBuiltFromAnOldRowIsRefused`, `TestAChangeKeepsEveryColumnItDoesNotSet`), and each test was checked to fail with its layer removed.

The fake gateway (`gatewaytest`) counts every call it receives, refused ones included, and records what each call carried. So the money tests assert what really reached the gateway: a double click, two tabs or a late answer send `Capture` exactly once, and every call carries the intent's amount, currency and reference.

**Attempt** (the source of truth):

| From | To | When | Fields set |
|---|---|---|---|
| `created` | `requires_action` | 3-D Secure needs a challenge | `next_action`, `gateway_data`, `payment_method_details` |
| `created` | `processing` | the authentication result is not known yet | `gateway_data`, `payment_method_details` |
| `created` | `capturing` | authenticated without a challenge (frictionless 3-D Secure), or a method with no authentication step (Apple Pay, `authentication_method = device`) | the authentication fields, `payment_method_details`, `capturing_at` |
| `created`, `requires_action`, `processing` | `failed` | declined or errored before capture, or left `created` for two minutes (5.6) | `failure_code`, `gateway_failure_code` if the gateway gave one, authentication fields if known |
| `requires_action` | `processing` | the customer came back from the bank and the result is not known yet | `next_action = NULL` |
| `requires_action` | `capturing` | the customer came back and `Continue` reads the authentication as passed in the same answer | `next_action = NULL`, the authentication fields, `capturing_at` |
| `processing` | `requires_action` | the gateway asks the customer for another step. No v0.1 flow does this, but the move is allowed from the start so later flows add no new transition: a challenge after "check later", a challenge after the 3-D Secure device check, an OTP after a redirect. | `next_action`, `gateway_data` |
| `created`, `requires_action`, `processing` | `expired` | `expires_at` passed, or its session expired | `next_action = NULL` |
| `processing` | `capturing` | authenticated | `authentication_method`, `authentication_status`, `eci`, `liability_shift`, `capturing_at` |
| `created`, `requires_action`, `processing` | `canceled` | the merchant or the customer | `cancellation_reason`, `next_action = NULL` |
| `capturing` | `succeeded` | approved | |
| `capturing` | `failed` | a definite decline, or reconcile found nothing at the gateway more than 10 minutes after `capturing_at` (6.7) | `failure_code`, `gateway_failure_code` if the gateway gave one |
| `succeeded`, `failed`, `expired`, `canceled` | none | final | |

`capturing` is never canceled or expired; only the gateway's answer ends it.

**Side effects in the same transaction:**

- Into `succeeded`: the intent becomes `succeeded` (`succeeded_at`) and the session `complete` (`completed_at`). There are no other open attempts to cancel.
- After every move, the intent's status follows its one active attempt. This is Stripe's model ([PaymentIntent lifecycle](https://docs.stripe.com/payments/paymentintents/lifecycle)): "If the payment attempt fails (for example, due to a decline), the PaymentIntent's status returns to `requires_payment_method` so that the payment can be retried."

  | Active attempt | Intent |
  |---|---|
  | none (no attempt yet, or the last one failed, expired or was canceled) | `requires_payment_method` |
  | `created`, `processing`, `capturing` | `processing` |
  | `requires_action` | `requires_action` |
  | it `succeeded` | `succeeded` |

  `succeeded` and `canceled` are the intent's own decisions and final; the statuses in between mirror the current attempt. The intent's status is stored because the payments list filters on it, and only `transition` writes it.

**Intent:** derived as above. How it ends:

| To | When | Fields set |
|---|---|---|
| `succeeded` | its attempt succeeded | `succeeded_at` |
| `canceled` | the merchant canceled it; refused if an attempt is capturing or succeeded. Open attempts are canceled with `merchant_canceled`. | `canceled_at`, `cancellation_reason = merchant_canceled` |
| `canceled` | its session expired unpaid; skipped while an attempt is capturing | `canceled_at`, `cancellation_reason = expired` |

**Checkout session:**

| From | To | When | Fields set |
|---|---|---|---|
| `open` | `complete` | its intent succeeded | `completed_at` |
| `open` | `expired` | `expires_at` passed and no attempt is capturing | |
| `open` | `canceled` | the merchant canceled it (only merchants cancel sessions, so there is no reason column); same rules as canceling the intent | `canceled_at` |

### 6.3.1 Failure codes

Our own stable codes, part of the public API: few, snake_case, and only ever added, never renamed. They are Go constants stored as `VARCHAR`. The gateway's own code (for MPGS, `response.gatewayCode`) is stored next to ours in `gateway_failure_code`, so "why was this declined" can still be answered when the request log has a gap (it fails open, 6.2) or has been pruned. It is shown in the dashboard and is not part of the stable API. The gateway's full answer is in the request log's response body, in the dashboard's "Debug requests" section.

| Code | Meaning |
|---|---|
| `card_declined` | The bank declined, with no more specific reason. |
| `insufficient_funds` | Not enough money on the card. |
| `expired_card` | The card has expired. |
| `incorrect_cvc` | Wrong security code. |
| `authentication_failed` | The customer failed or did not complete 3-D Secure. |
| `authentication_unavailable` | 3-D Secure could not run for this card. |
| `blocked` | Blocked by risk or fraud rules. |
| `customer_aborted` | The customer aborted at the bank or gateway. |
| `card_not_supported` | The card type or method is not enabled for this merchant. |
| `retry_limit_exceeded` | Too many tries with this card. |
| `processing_error` | Something failed on our side or the gateway's, and nothing was charged. |

### 6.4 Public API

- The public API is served three ways from the same handlers: REST (`GET /v1/paymentIntents/pi_...`, `POST /v1/checkoutSessions`), ConnectRPC (a `POST` to `/<package>.<Service>/<Method>` with the whole request message in the body, [Connect protocol](https://connectrpc.com/docs/protocol/)), and gRPC or gRPC-Web. Protos are the single source of truth for the server, the TypeScript and Go clients, and the docs.
- The API is split by who calls it, so each part accepts only its own credentials:

  | Namespace | Called by | Credential | Contents |
  |---|---|---|---|
  | `fidraq.checkout.v1` | the payment element, from the checkout origin only (5.10) | the session's client secret | the checkout view, preparing a method, and creating, reading, continuing and canceling attempts |
  | `fidraq.payments.v1` | the dashboard; merchants' servers | dashboard session cookie; secret API key (6.4.2) | intents, sessions, links, payment method domains: create, read, list, cancel |
  | `fidraq.dashboard.*` | the dashboard only | dashboard session cookie | sign-in, workspaces, projects, gateways (6.10). Private: may change at any time. |

  The dashboard uses the same payments API that merchants' servers will, so the two can never drift apart. A read both sides need (an intent) is two thin handlers on the same door.
- The handlers use connect-go v2 (`connectrpc.com/connect/v2`): handlers take and return plain messages, interceptors wrap the whole call, and each API is one `connect.Server` with its own interceptors, mounted on the one chi router at `/<package>.<Service>/`. One HTTP server serves everything. Every API runs `protovalidate` on requests (ids' shapes, required fields); the rules that need the database or the money package stay in the services, so they are written once.
- Every service carries `google.api.http` annotations, the private dashboard ones too (for example `get: "/v1/paymentIntents/{payment_intent_id}"`), and a test fails if a public method has none. [Vanguard](https://github.com/connectrpc/vanguard-go) serves `fidraq.payments.v1` as REST from them on `API_URL` under `/v1/`, mounted on the same `connect.Server` as Connect and gRPC, so REST passes the same API key check, rate limits, validation and error mapping; there is no second code path. The dashboard API stays Connect only, since only diwan calls it.
- **REST JSON.** One JSON codec serves the payments API over REST and Connect: lowerCamel names in answers (requests accept snake_case too), fields without a value left out, enums as names (`STATE_SUCCEEDED`), durations as `"3600s"`. An unknown field or query parameter is refused with `FIELD_UNKNOWN` naming it, never dropped, so a typo such as `metdata` fails loudly instead of losing the metadata. The checkout and dashboard APIs keep Connect's default of ignoring unknown fields: their only callers (the payment element and diwan) ship with khazina, and during a rolling deploy a newer page may briefly talk to an older server. A POST custom method such as `:cancel` takes an empty body. Bodies are capped at 64 KiB on both protocols; a larger one is `REQUEST_TOO_LARGE` (400, not 429, so clients do not retry it), and a body that is not JSON is `REQUEST_MALFORMED`. A path no method serves is `NOT_FOUND` and a known path with the wrong method is `METHOD_NOT_ALLOWED` (405, with `Allow`), both in the caller's language, though they are answered before any handler runs.
- **OpenAPI.** `protoc-gen-connect-openapi` writes `docs/openapi/payments-v1.yaml` (OpenAPI 3.1) from the annotations and proto comments during `mise run gen`, REST routes only, with both ways to send a key; `check:gen` fails when it is stale. Nothing in it is written by hand: the `Idempotency-Key` header on the two creates comes from a `gnostic.openapi.v3.operation` option on those RPCs, and gnostic's Go is generated into khazina's own proto folder from its buf module, so khazina takes no Go dependency on the old gnostic module. MPGS's notification endpoint is left out: merchants never call it.
  The docs need more than the shape, and that comes from the protos too: every RPC has a `gnostic.openapi.v3.operation` summary (its title in the docs), fields carry `gnostic.openapi.v3.property` examples (realistic ids, amounts and states, so each example response is one that could really happen), and the `account_id` and `environment` request fields the dashboard sends are marked `google.api.field_visibility` `DASHBOARD`, which the generator leaves out of the public file because a secret key already says which account and mode it works in. These are documentation-only options: they change no wire format and no generated Go or TypeScript type.
- **Developer docs.** `docs/site` is the docs site for `docs.fidraq.com`, built with Astro Starlight on bun and checked by `mise run lint:docs`: the full build, after which every internal link and `#anchor` on every built page, sidebar and Next links included, must point at a page and an id that exist. The guides are MDX in Arabic and English. The API reference is built at build time from `docs/openapi/payments-v1.yaml` by our own pages, with samples in curl, Node, Python and Go made from the field examples, so the reference cannot drift from the API, and the build fails on a call it cannot place. Every page is also served as Markdown at its address plus `.md`, and `llms.txt` and `llms-full.txt` are generated, so coding agents read the same text people do. The interface text lives in `docs/site/src/i18n/<lang>.json`, and the build fails when the languages' keys differ. The error table comes from khazina's locale files, and the prompt for AI agents is one file, `docs/agent-prompt.md`, shown both in the docs and on the dashboard's API keys page. The test cards are one file, `docs/test-cards.json`, read by the docs, the e2e tests and the dev sandbox. The HTTP status table is one file, `docs/http-statuses.json`, and an apierr test fails when khazina can send a code it does not list or it lists one khazina never sends. The reference is English only: on Arabic pages its links stay on the English pages, and the header marks it. Examples are Saudi (SAR amounts, +966 numbers), and Arabic text writes the brand as فِضْرَق.
- **One look.** The JavaScript packages form one bun workspace at the repository root, with one lockfile and one `bun audit`. `packages/brand` (`@fidraq/brand`) holds what every surface shares: the colour tokens for light and dark, the IBM Plex Sans, Plex Sans Arabic and Plex Mono fonts, the wordmarks and the favicon. diwan and the docs map their own variables onto these tokens, so the dashboard and the docs cannot drift apart. diwan's image is built from the repository root for the same reason.
- **Breaking changes.** `mise run lint:breaking` compares the protos with the `v0.1.0` tag (`buf breaking`, category `FILE`, dashboard packages ignored) and fails if a REST route of `v0.1.0` is gone, because `buf breaking` does not read `google.api.http`. Until the tag exists it only says so: the API is not frozen before the release. CI checks out the full history so the tag is there. (5.11). Until then the protos may change.
- The dashboard signs in with an emailed 6-digit code and holds an opaque `__Host-fidraq_session` cookie (HttpOnly, Secure, SameSite=Strict, `Path=/`). Only the cookie's SHA-256 is stored; a session ends after 7 days unused or 30 days at most, every sign-in makes a new one, and signing out deletes it. There are no JWTs or refresh tokens. The code is tied to the browser that asked for it by a second cookie, `__Host-fidraq_sign_in`, for 10 minutes: only its hash is stored, and the code is stored as an HMAC keyed by that cookie's secret. A code allows 5 tries; the page offers a new code after a 30-second countdown (`resend_time`), a guard against double clicks only; the server's limits are the ones that follow; an address gets at most 10 emails an hour, so at most 50 guesses an hour however many browsers ask; a network (an IPv4 address or an IPv6 /64) gets at most 30 wrong codes an hour, after which even a right code from it waits (counted per network, never per address, so a stranger's guessing does not pause the owner; a stranger can still use up an address's 10 emails an hour, which the owner then waits out); each client IP gets `SIGN_IN_EMAILS_PER_MINUTE` emails a minute. The same answer comes back for known and unknown addresses; the first sign-in creates the user. The dashboard interceptor refuses any request whose `Origin` is present and is not the dashboard's (`DASHBOARD_ONLY`), on top of SameSite=Strict.
- Every other credential is a bearer token (a secret API key may also be the username of HTTP basic auth with an empty password, as in Stripe's `curl -u sk_test_...:`, and nothing else is accepted that way) ([RFC 6750](https://www.rfc-editor.org/rfc/rfc6750#section-1.2): "any party in possession of the token ... can use the token") in `Authorization: Bearer <token>`. Its shape says what it is: `cs_..._secret_...` is a session's client secret (a `Customer`, 5.10), and `sk_test_...` or `sk_live_...` is a secret API key (an `APIKey`, 6.4.2). Prefixes make tokens identifiable, which also lets secret scanners catch leaked keys ([GitHub](https://github.blog/engineering/platform-security/behind-githubs-new-authentication-token-formats/)). Credentials never go in request messages.
- Each API has its own interceptor. It checks only that the credential is real (a lookup by its hash, or the client secret's check) and builds the `Caller` (6.1); whether that caller may touch a row is decided in payments, which owns the rows.
- The payment element is the checkout API's only browser client (5.13). It gets the session's client secret from fidraq.js and sends it as the bearer token:

  ```
  POST /fidraq.checkout.v1.CheckoutService/CreateAttempt
  Authorization: Bearer cs_7n42DGM5Tflk9n8mt7Fhc7_secret_Xq3...
  {"paymentIntentId": "pi_...", "idempotencyKey": "6f1c3a52-6a0e-4c35-9a59-2d1f0b7e8c41", "card": {"token": "SESSION0002..."}, "browser": {...}}
  ```

  The element calls the API on its own domain (`CHECKOUT_URL`), so Fidraq sends no CORS headers on the checkout API, browsers block other websites' scripts from calling it, and a browser call with any other `Origin` is refused (5.10). The payments API on `API_URL` answers CORS for any origin: it takes a bearer token, never a cookie, so another website gains nothing from calling it. It takes only secret API keys (6.4.2) and answers `API_KEY_REQUIRED` to anything else; the dashboard reaches the same services on its own origin under `/api` with its session cookie. Anyone can still call it outside a browser; the client secret opens one session and only the limited powers in 5.10, which is what keeps that safe. The link page (`/l/plink_...`) needs no credential; it is HTML served by the checkout transport.
- Attempt requests:

  ```proto
  message CreateAttemptRequest {
    string payment_intent_id = 1;
    string idempotency_key = 2;   // a fresh UUID per try
    BrowserDetails browser = 3;   // what 3-D Secure sends the bank: screen size, color depth, language, time zone
    oneof method {
      CardInput card = 4;
      ApplePayInput apple_pay = 7; // v0.1.1
    }
    CustomerDetails customer = 5;              // what the customer typed (5.3)
    optional string takeover_attempt_id = 6;   // Pay here instead (5.4)
  }

  message CardInput {
    oneof source {
      string token = 1; // whatever the gateway's card form produced; for MPGS, the session id
    }
  }

  message ContinueAttemptRequest {
    string attempt_id = 1;
  }
  ```

  The token is opaque to payments: only the gateway's adapter and its card form understand it, and the core passes it on as `StartInput`. `source` is a `oneof` with one member from the start, so raw card fields can join it if Fidraq is ever PCI DSS certified to receive them, as Stripe's `card` takes either card fields or a token ([PaymentMethod](https://docs.stripe.com/api/payment_methods/create)). Turning a plain field into a `oneof` later would keep the wire format but break generated client code. `ContinueAttempt` carries only the attempt id: the adapter reads the result from the gateway itself.
- Each host serves only its own side. `CHECKOUT_URL` (for example `checkout.fidraq.com`) serves the checkout pages, fidraq.js and `fidraq.checkout.v1`; `API_URL` (for example `api.fidraq.com`) serves `fidraq.payments.v1` for merchants' servers; `DASHBOARD_URL` (for example `dashboard.fidraq.com`) serves the dashboard's pages, and khazina serves `fidraq.dashboard.*` and `fidraq.payments.v1` for it under `/api` on that host (Caddy in production and Vite in development pass `/api` through), so the session cookie stays first-party and needs no CORS. A request for another side's path, or from any other host, is 404, so a checkout page can never be framed or scripted into calling a merchant endpoint on its own origin. When settings name the same host (development on `localhost:8080`, or a self-hoster on one domain), that host serves each side; when all three name one host, khazina serves everything on any `Host`, so the host check no longer separates the sides. `/health` answers on any host, because Kubernetes probes the pod by IP.
- Checkout pages live at `/c/cs_...` and `/l/plink_...` on the checkout host. The old per-merchant custom domains (the tenant-by-host middleware) are removed in v1. Because sessions and links are found by their global ids, custom domains can return later as a mapping from host to account, without changing URLs or ids; the README no longer advertises them.
- Session and attempt ids are keys (5.10), which only works because they are random UUIDs (version 4, from `gen_random_uuid()`). They must never become time-ordered UUIDs (version 7), which would make URLs guessable.
- Public ids are a prefix plus the UUID encoded in base62 (22 characters), for example `pi_7n42DGM5Tflk9n8mt7Fhc7`: `pi_` (intents), `cs_` (sessions), `plink_` (links), `att_` (attempts), `gw_` (gateways), `greq_` (gateway requests), `pmd_` (payment method domains), `acct_` (accounts) and `org_` (organizations). Accounts have prefixed ids too, so dashboard URLs (`/acct_…/payments`) and every API speak the same id. The database stores plain UUIDs; encoding and decoding happen only at the edges. They are fixed before checkout URLs ship, because URLs cannot change afterwards.
- Error messages name rows by their public ids (`session cs_... is canceled`), never by the UUIDs the database stores, so a message can be pasted into a support request and searched.
- Lists take `page_size` and `page_token` and return `next_page_token`, empty on the last page ([AIP-158](https://google.aip.dev/158)). The token is the keyset cursor (6.1), base64url-encoded; clients treat it as opaque, and a token that does not decode is `invalid_argument`.
- Idempotency keys come two ways. The request field `idempotency_key` is a version 4 UUID (any case; lowercased, so a retry in another case still matches); keeping it a field, as [AIP-155](https://google.aip.dev/155) asks, puts it in generated clients and docs. The name departs from AIP-155's `request_id` on purpose: payment developers know Stripe's idempotency key. REST and Connect calls may instead send Stripe's `Idempotency-Key` header: 1 to 255 printable ASCII characters with no space at either end, sent once, used exactly as sent, so `order-1001` works. A header that breaks these rules is `IDEMPOTENCY_HEADER_INVALID`. If both come and differ, the request is `IDEMPOTENCY_KEYS_DIFFER`, never one silently winning. Only creates use a key; on every other call the header is ignored, as Stripe ignores it on calls that are safe to repeat, because Stripe's SDKs send it on every POST.
- Attempts need one (from the checkout) and keep theirs on the attempt row. Creating a checkout session or a payment link takes an optional one, kept in `idempotency_keys` for 24 hours, as Stripe keeps keys ([Idempotent requests](https://docs.stripe.com/api/idempotent_requests)): within that time the same key with the same request returns what the first made, and after it the key is free again, so a shop that uses order ids as keys can make a new session for an order the next day. A key row holds the account, the environment, the key, the operation (`checkout_session.create`, `payment_link.create`), a SHA-256 fingerprint of the cleaned request and the id of what it made, with the account, environment and key as the primary key, so one merchant's key never collides with another's. A key reused with a different request or for the other operation is `IDEMPOTENCY_KEY_REUSED`. The lookup ignores expired rows and runs before the active gateway is checked, so a retry still returns the first session after the gateway changes. The create and its key row commit in one transaction, which first deletes this key's row if it has expired; two requests racing with one key both get the same object, because the second insert hits the primary key and reads the first. Only successes are stored, so a create that failed can be retried with the same key (Stripe also stores the first failure; Fidraq does not, on purpose, so a refused request can be fixed and resent). An hourly job deletes expired keys. The fingerprint uses fixed JSON names and leaves out empty fields, so a release may add a field (empty by default) without breaking a key made before a deploy, and a pinned test fails if the encoding of today's fields ever changes. An attempt's fingerprint covers what decides it (method, card token, take-over target, customer details); browser details and the payer's IP are left out, since a retry from a reconnected phone may differ in them.
- **Metadata.** Up to 20 string pairs of the merchant's own (keys of 1 to 40 characters, values of up to 500, one line each), set when a session or link is created. They live on the payment intent: a session writes its metadata to its intent, and a link copies its metadata onto every intent it makes, so webhooks and lookups find them in one place. The proto checks them with a shared rule (`fidraq.validate.v1.metadata`) and the service checks them again; the database stores a JSON object that is never null.
- Money in the API is a decimal string plus a currency (`"150.00"`, `"SAR"`). Requests may drop trailing zeros (`"12.5"`); responses always show the currency's full minor digits (`"12.500"` for BHD, `"1500"` for JPY). The digits are ISO 4217's (5.14) and never cross the API: clients that need them use the same ISO table. In Go it is always `money.MinorAmount` and `money.Currency`.

### 6.4.1 API style

The protos follow Google's API Improvement Proposals ([AIPs](https://google.aip.dev)) unless this section says otherwise, and `mise run lint:proto` runs Google's [API linter](https://linter.aip.dev) on every proto next to `buf lint`:

- Get, Create, Update and custom methods such as `:cancel` return the resource itself, not a wrapper; List returns a `List...Response` with `next_page_token` ([AIP-131](https://google.aip.dev/131), [133](https://google.aip.dev/133), [134](https://google.aip.dev/134), [136](https://google.aip.dev/136)). Delete returns `google.protobuf.Empty` ([AIP-135](https://google.aip.dev/135)).
- Every field says how it behaves with `google.api.field_behavior`: `REQUIRED`, `OPTIONAL`, `OUTPUT_ONLY` or `INPUT_ONLY` ([AIP-203](https://google.aip.dev/203)). Every message, field, enum value and method has a doc comment; they are the API docs.
- Life cycles are `State` enums with a `state` field; times are `*_time` timestamps (`create_time`, `cancel_time`); currencies are `currency_code`, regions `region_code`, languages `language_code`; lifetimes are `ttl` durations ([AIP-216](https://google.aip.dev/216), [142](https://google.aip.dev/142), [143](https://google.aip.dev/143)).
- URIs are camelCase collections: `/v1/paymentIntents/{payment_intent_id}`, `/v1/checkoutSessions`, `/dashboard/v1/gateways/{gateway_id}:activate`.
- Update takes the resource and an optional `update_mask` ([AIP-134](https://google.aip.dev/134)). Only the named fields change, so `active: false` can be sent, which a message alone cannot tell apart from "not set". `*` means every field that can change; without a mask, every field set to a non-default value changes. A path that cannot change is `UPDATE_MASK_INVALID`. A gateway's password is not part of the `Gateway` resource (it is never returned), so it is replaced with its own method, `SetGatewayPassword`, not with Update.
- Input rules live in the proto as protovalidate rules, so an error's field path (`account.display_name`) always comes from the generated descriptors, never from a hand-typed string. Names people read (organization, business and user names) share one rule, `fidraq.validate.v1.display_name`: not blank, at most 100 characters once trimmed, one line with no control or text-direction characters. The Go domain checks the same rule again for callers that skip the API. Deviation from AIP-134: protovalidate checks a field whatever the `update_mask` says. That costs nothing today because `display_name` is the only field those Update methods change, but a resource that gains a second updatable field needs its rules to allow the unset value.
- Errors follow [AIP-193](https://google.aip.dev/193) (6.9).

Where Fidraq looks like Stripe instead, on purpose:

- Resources are named by prefixed ids (`pi_...`, 6.4), not AIP-122 resource names such as `accounts/a1/paymentIntents/p1`. Ids are what merchants already know from Stripe, they are short enough for URLs and support requests, and the prefix says what an id is. So requests carry `payment_intent_id` where AIP has `name`, and resources have `id`.
- A collection belongs to an account and an environment, sent as `account_id` (an `acct_` id) and `environment`, not as an AIP-132 `parent`.
- Create takes the resource's fields flat in the request (`amount`, `currency_code`, ...), as Stripe does, not a resource message plus an id.

- An account's payment settings are `PaymentSettings` in the public API (`GetPaymentSettings`, `UpdatePaymentSettings` with an `update_mask`), an [AIP-156](https://google.aip.dev/156) singleton per account and environment, taking `account_id` and `environment` instead of a `name` such as `accounts/a1/paymentSettings`. They hold `default_currency_code`, the currency new payments and links start in, and the read-only `currency_codes` the account can charge (the routed currencies). With one chargeable currency and nothing picked, the default is that currency; with several it stays empty until the merchant picks one, and the dashboard asks them to, because any guess (the alphabet, the first route) would be wrong for someone. A stored default that no gateway takes any more is not used, and setting one that no gateway takes is `CURRENCY_NOT_ACCEPTED`.
- The dashboard's Home summary is `GetActivitySummary`, an [AIP-156](https://google.aip.dev/156) singleton: one per account and environment, read with Get. Following the id style above, it takes `account_id` and `environment` instead of a `name` such as `accounts/a1/activitySummary`, and it takes the viewer's IANA `time_zone`, because times are stored in UTC and "today" depends on who is looking.
- Lists filter with typed fields, as Stripe's list parameters do, not with an [AIP-160](https://google.aip.dev/160) `filter` string: `ListPaymentIntents` takes `states`, `payer_email` (the email on the checkout or typed while paying, case ignored), `amount` with `currency_code`, and `needs_attention` (declined and not paid since, or waiting on the bank over 30 minutes, in the last 24 hours, leaving out payments whose checkout has run out and is about to be canceled: the payments the Home summary counts), `ListCheckoutSessions` takes `payment_link_id` and `payment_intent_id` (Stripe's `payment_intent` parameter; a payment has at most one session, so this finds the session that collects it). Typed filters are checked by protovalidate, show up in the generated REST and SDK docs, and need no filter grammar on the server.

- `ListEvents` continues after `after_event_id`, the last event a shop handled, instead of an [AIP-158](https://google.aip.dev/158) `page_token`: the place to continue from is something the shop already stores, it never expires, and it is safe across late commits (6.4.3). It still returns `has_more`.

- There is no publishable key in v0.1. Stripe's browser code needs `pk_...` because Stripe.js calls Stripe's API from the merchant's page; fidraq.js never does (5.13), and the client secret alone opens one session. A publishable key can be added with API keys if fidraq.js ever creates things on its own.

`proto/api-linter.yaml` turns off only the linter rules that check those three things, and says why. Every other rule runs; a single exception is turned off next to the field or method, with the reason, in the form the linter documents (`(-- api-linter: ... --)`).

The protos are the public contract, and they carry no language options (no `go_package`, no `java_package`); `proto/buf.gen.yaml` sets the Go import path at generation time. The generated Go lives inside the server, in `khazina/internal/transport/proto`, where business code cannot import it (a lint rule keeps protobuf and connect inside `internal/transport`); the TypeScript is generated into diwan. Generation runs offline with plugins pinned like every other tool: the Go plugins in `mise.toml`, the TypeScript ones in diwan's `package.json`. Clients in other languages will not come from this repository: when the public API launches, the protos go to the Buf Schema Registry, which builds packages for each language from them, and an OpenAPI description is generated from the `google.api.http` annotations for REST users and SDK generators.

### 6.4.2 API keys

- **Shape.** `sk_test_` or `sk_live_`, then 43 random base62 characters (32 bytes from `crypto/rand`), then a 6-character base62 CRC32 of everything before it. The checksum lets the server refuse a mistyped or truncated key without touching the database; it is public and proves nothing, so it is never a security check. The prefix is for people and secret scanners: the key's mode is read from its database row, never from its prefix.
- **Storage.** Only a SHA-256 hash of the secret is stored, with a unique index that finds the key in one lookup. A plain hash is enough because the secret has 256 bits of randomness, so there is nothing to guess and no need for a slow password hash. The last 4 characters are kept to tell keys apart. The secret is returned once, in `CreateApiKey`'s answer, and never again. That is also why `CreateApiKey` takes no `idempotency_key`: a retry could not return the secret, so a lost answer just means revoking that key and creating another.
- **Scope.** A key belongs to one account and one mode and has full access to the payments API in them: intents, sessions, links, domains and settings. It never reaches gateways, raw gateway requests or anything in the dashboard API (`DASHBOARD_ONLY`). Restricted keys, if they come, are a smaller permission set in `KeyScope`, since payments asks for permissions, never roles (6.9).
- **The key decides.** `account_id` and `environment` are optional on payments requests: a key fills them in, and a request that names another account (`API_KEY_ACCOUNT_MISMATCH`) or the other mode (`API_KEY_TEST_ONLY`, `API_KEY_LIVE_ONLY`) is refused rather than silently corrected. A dashboard call must still send both. By-id calls check the fetched row's account and mode, so another mode's or account's object is `NOT_FOUND`, exactly as for a stranger.
- **Who manages keys.** Owners and admins create, list and revoke keys in the dashboard (Developers, then API keys); members cannot even see them. A key keeps working after the person who created it leaves the organization or loses their role, as with Stripe: a key belongs to the business, not the person, and an admin revokes it when that is wrong. An account has at most 20 active keys per mode; the count runs under a lock on the account row, so concurrent creates cannot pass it.
- **Revoking** takes effect on the next call: nothing caches a key. There is no rolling (a new secret on the same key) in v0.1; create a new key, deploy it, then revoke the old one.
- **Limits.** Each key may make `API_KEY_CALLS_PER_MINUTE` calls (default 1,500), each with its own allowance. Each address (an IPv4 address or an IPv6 /64) may send `API_KEY_FAILURES_PER_MINUTE` unknown or revoked keys (default 20); after that its bad keys get `RATE_LIMITED`. The failure limit is checked only when a key fails, so a valid key keeps working from an address that also sends bad ones, and a shared address cannot lock a merchant out. A refused key still costs one indexed lookup, which is all a valid one costs too.
- **Last used** is shown to the minute. The lookup reports from the database clock whether the stored time is a minute old, and only then is it written, so a busy key costs one small write a minute. A failure to write it is logged and never fails the call.
- **Logs and traces** carry the key's id (`key_...`), never its secret.


### 6.4.3 Events and webhooks

**Events.** The unit of work (6.3) writes an event in the same transaction as the change it describes, so an event exists exactly when its change does. The types are `payment_intent.succeeded`, `payment_intent.payment_failed` (one per failed attempt; the customer can try again), `payment_intent.canceled`, `checkout_session.completed`, `checkout_session.expired` and `checkout_session.canceled`; refund events arrive with refunds. The unit of work compares the intent and session status before and after its work, so no code path can change a status without its event. Each event row (`payments.events`) holds the whole `fidraq.payments.v1.Event` as the API's JSON: id (`evt_`), type, account, environment, time, and a copy of the payment intent or checkout session as it was at that moment. A late delivery or a catch-up read therefore shows what happened then, not newer state. The copy of a checkout session leaves out its `client_secret`, because merchants log webhook bodies and that secret drives the checkout. Only things the merchant may see become events; gateway calls, retries and alerts never do. Events are kept 30 days and then deleted by an hourly job.

**Catch-up.** `fidraq.payments.v1.EventService` has `GetEvent` and `ListEvents`, readable with an API key. `ListEvents` returns events oldest first after `after_event_id`, the last event the merchant handled, so a server that was down longer than webhooks retry can store one id and continue from it. Transactions commit in a different order than they start, so neither `created_at` nor a sequence number alone is a safe place to continue from: an event written early by a transaction that commits late would land behind the merchant's saved place and never be seen. Each event records its writing transaction (`xact_id`, `pg_current_xact_id()`) and a `seq`. `ListEvents` orders by `(xact_id, seq)`, continues after the saved event's pair, and returns only events whose transaction is older than the reader's snapshot `xmin`, the oldest transaction still running. Every transaction below `xmin` has finished, so nothing can ever appear behind a saved place. An event shows a little later while an older transaction is still open, never out of order and never skipped. A test opens two transactions that commit in the other order and checks this; it fails on a `seq`-only cursor. The price: `xmin` covers the whole database, so any long write transaction, in any area, holds catch-up back until it ends. Reading `pg_snapshot_xmin(pg_current_snapshot())` is the one computed value in these queries, allowed like `SELECT NOW()`, because only the database knows it. An `after_event_id` older than 30 days, or not in this account and mode, is refused with `EVENT_TOO_OLD`. This deviates from AIP-158 page tokens on purpose; the reason is written on the request.

**Endpoints.** Owners and admins add up to 16 endpoints per account and mode (counted under a per-account advisory lock), each with an https URL, a description and the event types it gets. An address must be on the public internet: a literal private, loopback, link-local or reserved IP, `localhost`, `.local`, `.internal` and single-label names are refused when saved, and every connection is checked again after DNS (`internal/pkg/publichttp`), so a name that later resolves to an internal machine is refused too. Redirects are not followed, because a redirect could point at an address the check never saw. The signing secret is a Standard Webhooks `whsec_` secret (32 random bytes), encrypted like gateway passwords and bound to the endpoint id; owners and admins can show it again. There is no test or live prefix on it, because the official Standard Webhooks libraries strip `whsec_` and decode the rest as base64.

**Delivery.** Writing an event also creates one delivery row per enabled endpoint that listens to its type, and queues a River job, all in the same transaction. The job signs the body the Standard Webhooks way (`webhook-id` = the event id, `webhook-timestamp`, `webhook-signature: v1,<HMAC-SHA256 of id.timestamp.body>`), checked against the spec's own published example, and POSTs it with a 15-second limit. Any 2xx counts. Otherwise it records the status, the first 1 KiB of the answer (cut on a character boundary, with invalid bytes dropped, so any answer can be stored) or a failure code (`timeout`, `dns`, `tls`, `refused`, `not_public`, `not_https`, `connection`; never the raw error, which could reveal internal addresses), and schedules the next try 1 minute, 5 minutes, 30 minutes, 2, 6, 18 and 46 hours later: 8 tries over about 73 hours, so the last one comes after the three-day turn-off and an endpoint with a single failing event still reaches it. Each try is its own job and the time comes from the database. A resend starts a new generation of the delivery under a row lock; a job from an older generation finds it is stale and neither sends nor records, so a resend never runs next to the retries already scheduled. Receivers skip duplicates by `webhook-id`, which a resend keeps. The first failure marks the endpoint failing; a success clears it. After three days of failures the endpoint is turned off in the same transaction as that failure, its other waiting deliveries end as failed, and an email job for the account's owners and admins (taken from the permission table, in Arabic and English) is queued with it, so a crash cannot lose the email. Turning an endpoint off by hand ends its waiting deliveries the same way; turning it back on starts it afresh, with new events only. Updates lock the endpoint row and change only the fields in the mask. A delivery that never reached a server is not lost: the event stays readable through `ListEvents` for 30 days.

**Dashboard.** Developers → Webhooks lists the endpoints with their status; adding one picks events from a grouped list with a line on each, then shows the secret. The endpoint page shows the secret on request, the events, warnings while failing or after being turned off, and deliveries newest first with status, answer, tries and the next try, each with Resend.
### 6.5 Boundaries

Fidraq is a modular monolith: one binary made of bounded contexts. Payments is the core context; identity (users, organizations, login) is generic; billing arrives later as a supporting context.

Inside payments the layers follow ports and adapters:

- Driving adapters call in: Connect handlers, the templ checkout, River jobs and, later, provider callbacks. They map their world (proto, HTTP forms) to Go types and call a service.
- The services are the primary ports. They use plain Go types and never import protobuf, connect or the generated API types (a lint rule enforces it).
- The core is `transition`, the money rules and the gateway adapter interface.
- Driven adapters are the gateway adapters (MPGS today) and Postgres through sqlc. Payments uses sqlc directly rather than a repository layer, because some money rules live in Postgres on purpose.

Rules between contexts:

1. A context calls another only through its public Go API, never its tables: each context owns a Postgres schema and a store package (4), and a lint rule stops payments from importing `identity/store`. Payments uses identity's `Accounts` (the scope and account lookups) through a small interface it declares itself.
2. Dependencies point one way. Billing may call payments; payments never calls billing. Payments reports what happened through events (a transactional outbox, added with webhooks), and other contexts react to them.
3. No cycles, enforced with a lint rule on imports.
4. Calls between contexts never share a database transaction and always carry an idempotency key, as if the other context were remote.
5. Workflows that cross contexts (an invoice waiting to be paid) are sagas owned by the calling context, built from River jobs, events and idempotency keys.

Inside one context, services share internals freely.

### 6.6 Code structure

One package per bounded context. Inside payments, a shared core holds the dangerous parts, and thin structs per resource are the doors:

```
internal/payments/
  core.go         core: db, queries, the gateway resolver, the locked unit of work that writes every status
  moves.go        the attempt move table and how the intent follows its attempts
  steps.go        a gateway step mapped onto the attempt's columns: the contract's types never reach the store
  attempts.go     insert, take over, start, continue, capture, reconcile (unexported, used by the services)
  endings.go      cancel, expire, fail stuck attempts
  errors.go       ErrInvalid, ErrNotFound, ErrConflict (ActiveAttemptError carries the active attempt), ErrRateLimited, ErrGateway
  payments.go     New(...) *Payments, which builds the core once and every door on it
  intents.go      Intents   → PaymentIntentService
  sessions.go     Sessions  → CheckoutSessionService
  links.go        Links     → PaymentLinkService
  jobs.go         Jobs      → PaymentJobs (River workers only)
  gateways.go     Gateways  → GatewayService (the dashboard)
  adapters.go     Adapters: a stored gateway turned into an adapter (decrypted password, recorded HTTP client)
  interfaces.go   the service interfaces
  requestlog.go   the RequestLog the recorder writes to: the only code writing gateway_requests
  access.go       who may load a row: the customer's session, a visitor's link, or a user's Scope from identity
  store/          the payments schema: migrations, queries and the code sqlc generates from them
  gateway/        the contract adapters implement: Adapter, Step, Attempt, failure codes, the recorder
    gatewaytest/  the fake gateway, for tests only
  mpgs/           the MPGS adapter: maps MPGS answers to steps (6.7, 6.8)

internal/clients/mpgs/
                  a plain MPGS client: typed requests and responses, HTTP and auth, nothing about payments
  mpgstest/       sandbox helpers for tests: test cards, filling a session, answering a 3DS challenge
```

The gateway contract is its own package so that adapters import it and never the core: an adapter cannot call `transition` or read a session, and the compiler enforces it (lint rules back this up). Dependencies point one way: `payments → gateway ← mpgs`.

Each gateway is two layers. The client speaks the provider's API and knows nothing of attempts or steps; its contract tests run against the provider's sandbox. The adapter uses the client and holds every money decision. The client stays under `internal/` for now; if another project ever wants it, it moves to a public module of its own.

```go
type Payments struct {
    Intents  *Intents
    Sessions *Sessions
    Links    *Links
    Gateways *Gateways
    Jobs     *Jobs
}

func New(db *pgxpool.Pool, accounts Accounts, adapters *Adapters, cfg Config, options ...Option) (*Payments, error)
```

`Config` holds `CheckoutURL`, from which sessions and links build their URLs (`/c/cs_...`, `/l/plink_...`). `WithResolver` is the one option: tests pass a resolver that hands every gateway the fake adapter, so the API tests run the whole server against it.

- Accept interfaces, return structs: `New` returns concrete types; every caller holds only the interface it needs (interface segregation). The checkout handler holds `PaymentIntentService` and `CheckoutSessionService`; River workers hold `PaymentJobs`.
- `server/dependencies.go` is the composition root: everything is built there once and handed out. Dependency injection is manual, without a framework.
- Every door goes through the same core, so transactions and `transition` exist in one place only.
- Other contexts follow the same shape: `identity.New(...)` with `Auth`, `Organizations` and `Accounts`; later `billing.New(...)` with `Invoices`, `Subscriptions` and `Jobs`.

Transport is split by who calls it, one folder per audience, with no business logic:

```
internal/transport/
  dashboard/   Connect: fidraq.dashboard.* (sign-in, workspaces, projects, gateways) under /api on the dashboard host, and its cookies. Session cookie only.
  paymentsapi/ Connect: fidraq.payments.v1. The dashboard's session cookie under /api; secret API keys on API_URL. (Not `payments/`, which would shadow the payments package.)
  checkout/    everything the customer touches: fidraq.checkout.v1 and its limits, the hosted pages and the 3-D Secure return URL (5.12). Session id.
    pages/     the templ components, the Arabic and English copy, the script and style sheet
  apierr/      service errors to Connect errors with reasons and localized messages, and request validation (6.9), shared by every API
  rpc/         shared Connect plumbing: mounting a server, the bearer token, the peer IP, id and enum mapping, page tokens, update masks
  proto/       Go generated from the protos by mise run gen:proto; never edited by hand
  ratelimit/   the in-memory per-key limiter (5.11)
  middleware/  shared HTTP plumbing (logging, the client IP, the caller's language); not an API.
```

Two small packages serve every context: `internal/pkg/reason` holds every error reason code, and `internal/i18n` holds the Arabic and English messages for them (6.9).

Each folder's interceptor accepts only its own credentials (6.4), so a session id can never reach a merchant endpoint and a dashboard session never creates attempts.

### 6.7 MPGS capture mapping

How the MPGS adapter turns a PAY response into a step. Every PAY request sets `order.acceptPartialAmount` to `false` ([Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html)), so a payment is either approved for the full amount or rejected; there is no partial state.

 Values from the official [Pay](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Pay.html) docs: `result` is one of `SUCCESS`, `FAILURE`, `PENDING`, `UNKNOWN` (and `ERROR` for rejected requests); `response.gatewayCode` summarizes the outcome; `response.gatewayRecommendation` says what to do next. The working v0 code was used as evidence of real Credimax behavior, not as the design: this table is built from the docs and corrects v0 where they disagree (approval variants and partial approvals).

Before trusting any response, the adapter checks that it matches the request: order id, transaction id, transaction type `PAYMENT`, amount and currency. A mismatch is treated as unknown and alerts (`gateway_mismatch`). Authentication answers get the same check (order id, transaction `auth`, type `AUTHENTICATION`, currency, and the amount once it has been sent; Initiate Authentication answers with amount `0` because none is sent yet); a mismatch there is an error, so nothing is decided on it. Card details in an answer are only for showing: if they cannot be read, the adapter alerts and leaves them out, and never lets that change the payment's outcome.

Every PAY sends the customer's public IP as `device.ipAddress` (the attempt's `payer_ip`). On the Credimax sandbox a PAY without it, or with a private address such as `127.0.0.1`, is `BLOCKED` by the bank's own risk rule `MSO_IP_COUNTRY` (the country cannot be found), and the same PAY with a public IP is approved. So reading the right client IP (5.11, `TRUSTED_PROXIES`) decides whether payments work at all, and a local development setup must send a public IP on purpose. An empty `device.ipAddress` is worse: MPGS refuses the whole request as `INVALID_REQUEST`, so an attempt without a known IP leaves the field out.

Amounts in MPGS answers are decimals whose spelling varies (`1.000` in one answer, `1.0` in the request echo), so the adapter compares them as amounts in minor units, never as text.

Whether a PAY is over is read from two fields, not from the gateway code: the transaction's `result` and the order's `totalCapturedAmount`, which every PAY and Retrieve answer carries. The gateway code only chooses the failure code. On the sandbox every simulated failure (`DECLINED`, `EXPIRED_CARD`, `TIMED_OUT`, `ACQUIRER_SYSTEM_ERROR`, `UNSPECIFIED_FAILURE`, `UNKNOWN`) came back as `result: FAILURE` with the order `FAILED` and nothing captured, and Retrieve Transaction gives the same answer afterwards. Deciding by the gateway code alone would have kept `TIMED_OUT` and `UNKNOWN` capturing forever, because reconcile would keep reading the same final failure.

| `result` | Order's `totalCapturedAmount` | Attempt |
|---|---|---|
| `SUCCESS` | the full amount | `succeeded` |
| `FAILURE` | 0 | `failed`, with the failure code from the table below. The two later re-checks (below) run as they do for not found, so a capture that turns up anyway alerts. |
| anything else | | stays `capturing`; reconcile reads again, and after an hour a person is alerted (6.9). Every PAY sends `order.acceptPartialAmount: false`, so a capture for less than the full amount cannot happen; if it ever did, it lands here and is never shown as paid. |
| `ERROR`, cause `INVALID_REQUEST` | (no order in the answer) | `failed`, `processing_error`, alert: the request was rejected and not processed, so it is our bug |
| `ERROR`, any other cause (`SERVER_FAILED`, `SERVER_BUSY`, ...) | (no order in the answer) | stays `capturing`: not documented as "nothing happened" |
| no response (timeout, connection reset) | | stays `capturing` (5.2) |
| never sent (`gateway.ErrNotSent`): the transport's trace (`net/http/httptrace`) shows no connection was ever made, as with a DNS, dial or TLS handshake error | | `failed`, `processing_error`. Nothing reached the gateway, so nothing can have been charged, and the customer retries at once. Any doubt about whether bytes left is the row above. |

Failure codes for a final `FAILURE`:

| Gateway code | Failure code |
|---|---|
| `DECLINED`, `REFERRED`, `DECLINED_DO_NOT_CONTACT`, `DECLINED_AVS`, `DECLINED_AVS_CSC`, `DECLINED_PAYMENT_PLAN`, `DECLINED_PIN_REQUIRED`, `DECLINED_INVALID_PIN` | `card_declined` |
| `INSUFFICIENT_FUNDS` | `insufficient_funds` |
| `EXPIRED_CARD` | `expired_card` |
| `INVALID_CSC`, `DECLINED_CSC` | `incorrect_cvc` |
| `AUTHENTICATION_FAILED`, `NOT_ENROLLED_3D_SECURE` | `authentication_failed` |
| `BLOCKED` | `blocked` (risk rules, the merchant's or the bank's) |
| `ABORTED`, `CANCELLED` | `customer_aborted` |
| `EXCEEDED_RETRY_LIMIT` | `retry_limit_exceeded` |
| `NOT_SUPPORTED` | `card_not_supported` |
| anything else (`TIMED_OUT`, `ACQUIRER_SYSTEM_ERROR`, `SYSTEM_ERROR`, `UNSPECIFIED_FAILURE`, `UNKNOWN`, `LOCK_FAILURE`, ...) | `processing_error` |

MPGS also refuses a second charge on an order by itself: on the sandbox a second PAY with a new transaction id on a captured order is rejected ("Order already has an existing successful initial transaction"), and repeating the same transaction id returns the first payment without charging again (`totalCapturedAmount` stays at the amount). The design does not rely on either, since we never send a second PAY on an attempt (5.2), but both are a safety net behind ours.

**Reconcile.** The job is generic: it finds attempts whose `capturing_at` is over a minute old and calls the adapter's `Status`. The logic is per gateway, inside the adapter. For MPGS, `Status` calls [Retrieve Transaction](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Retrieve%20Transaction.html) for transaction `capture` in order `<attempt id>`, checks it matches the attempt, and decides with the same two tables. If the answer is still uncertain, the attempt stays `capturing`, the job retries with backoff, and after an hour it alerts a person.

**Not found.** MPGS answers a missing transaction with HTTP 400 and `{"result": "ERROR", "error": {"cause": "INVALID_REQUEST", "explanation": "Unable to find order <order> and transaction <transaction> for merchant <merchant>"}}` (confirmed on the Credimax sandbox; `khazina/internal/clients/mpgs/hurl/retrieve-transaction.hurl` repeats the check). `INVALID_REQUEST` also means a malformed request, so this reading is only used for our own retrieve call; anything else unexpected alerts instead of guessing.

Not found is not final at once, because a PAY can still land after our call gave up. It is final only when `capturing_at` is more than 10 minutes old; then the attempt is `failed` with `processing_error`. The clock is `capturing_at`, not the request log, which fails open. The PAY call's HTTP timeout (30 seconds) must stay far below this window.

Failing it is still a bet, so it is checked twice more, and so is every capture failed because MPGS answered `FAILURE`. In the same transaction ([transactional enqueueing](https://riverqueue.com/docs/transactional-enqueueing)), the unit of work (6.3) schedules a River job an hour later ([scheduled jobs](https://riverqueue.com/docs/scheduled-jobs)) whenever an attempt whose capture was sent moves from `capturing` to `failed`; a capture that never left (the call failed before it was sent) clears `capture_sent_at` and is not checked again. The job reads the capture again; if it turned up, it alerts once and stops, otherwise it schedules the last check a day after the failure. The checks never change the attempt themselves, and a person handles it.

### 6.8 MPGS authentication mapping

Authentication uses [Initiate Authentication](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Initiate%20Authentication.html) and then [Authenticate Payer](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Authentication%3a%20%20Authenticate%20Payer.html), which must use "the same orderId and transactionId submitted on the Initiate Authentication operation" (the shared `auth` transaction). The adapter reads `transaction.authenticationStatus` and `response.gatewayRecommendation`. One answer usually carries both, so the rows are checked from top to bottom and the first match wins: the authentication status is always read before the recommendation. On the Credimax sandbox a failed challenge returns `AUTHENTICATION_FAILED` together with `DO_NOT_PROCEED` (and gateway code `DECLINED`); read in the other order, every failed OTP would show the customer "Card declined".

| MPGS | Step |
|---|---|
| Initiate: `PROCEED` and `AUTHENTICATION_AVAILABLE` | call Authenticate Payer |
| `AUTHENTICATION_PENDING` with challenge data | `requires_action` with a `form_post` to the ACS URL with `creq` |
| `AUTHENTICATION_SUCCESSFUL` | `authentication_status = authenticated`, then capture |
| `AUTHENTICATION_ATTEMPTED` | `authentication_status = attempted`, then capture |
| `AUTHENTICATION_FAILED`, `AUTHENTICATION_REJECTED` | `failed`, `authentication_failed` (the docs: "You should not proceed with this transaction"). |
| `AUTHENTICATION_EXEMPT` | capture with `liability_shift = false`: an exemption from 3-D Secure was granted, so the merchant keeps the fraud liability. Rare outside Europe. |
| `AUTHENTICATION_UNAVAILABLE` | `failed`, `authentication_unavailable`: 3-D Secure could not run, so no payment goes through unprotected. This is a business decision: it gives up some sales, often on foreign cards, so the merchant never carries the fraud liability. A per-merchant setting to accept these can come later. |
| `AUTHENTICATION_NOT_SUPPORTED` | `failed`, `authentication_unavailable`, for the same reason. |
| any other status, recommendation `CHECK_TRANSACTION_STATUS_LATER` | stays `processing`; the checkout calls `ContinueAttempt` again while it polls (5.9). If the tab is closed, the attempt expires; no money has moved. |
| any other status, recommendation `DO_NOT_PROCEED` or `DO_NOT_PROCEED_ABANDON_ORDER` | `failed`, `card_declined` |
| anything else | `failed`, `processing_error`, and it alerts: no money moves during authentication, so failing is safe, and the alert shows us a case this table missed |

What the sandbox showed (`5123456789012346` frictionless, `5123450000000008` challenge, December 2026):

- Frictionless: Authenticate Payer answers at once with `SUCCESS`, `PROCEED`, `AUTHENTICATION_SUCCESSFUL`, `3ds2.transactionStatus = Y` and `payerInteraction = NOT_REQUIRED`. The ECI is in `authentication.3ds.acsEci`.
- That frictionless answer still carries an `authentication.redirect.html`: a form that posts the result to our return URL. Nothing needs it, because the API answer already holds the result, so the adapter ignores it and the checkout never renders it. If it ever were rendered, the return POST would find the attempt past `processing` and only read it (5.1).
- Initiate Authentication returns the invisible 3DS Method HTML (`redirect.html`, `3ds2.methodSupported = SUPPORTED`) even when the challenge follows; v0.1 does not render it (section 4).
- Cancelling at the bank and failing the challenge give the same answer, field for field (`AUTHENTICATION_FAILED`, `3ds2.transactionStatus = N`, `statusReasonCode = 04`). MPGS's v100 API has no field that tells a cancel apart: Retrieve Transaction documents only `3ds2.transactionStatus` and `3ds2.statusReasonCode` for the result. So a customer who cancels gets `authentication_failed`, never `customer_aborted`.
- The checkout's challenge works without a browser too: the emulator's page is a plain form, so the contract tests post `creq` to the ACS URL, pick the result and follow the forms back to the return URL (`mpgstest.Challenge`).
- Successful and attempted authentication say nothing about liability shift, so the adapter leaves `liability_shift` empty for them; only `AUTHENTICATION_EXEMPT` sets it (`false`).
- The return POST from the bank carries `order.id`, `transaction.id`, `result` and `response.gatewayRecommendation` in plain fields, plus an encrypted payload. The adapter ignores them and reads the transaction from MPGS (5.10).

### 6.8.1 MPGS notifications

MPGS can POST a [webhook notification](https://credimax.gateway.mastercard.com/api/documentation/integrationGuidelines/supportedFeatures/pickAdditionalFunctionality/webhookNotifications.html) when an order changes. Fidraq uses it so a customer who approved a payment in their bank app and then closed the page still gets their payment, and so unclear results settle in seconds instead of on the next reconcile.

**A notification is only a hint.** Its body is never trusted for state. It names an order, the order id is our attempt id, and Fidraq reads the truth from MPGS the same way it does without notifications. The docs say notifications are not meant for critical or real-time flows, so every guarantee holds without them: a lost, late, repeated or forged notification can cost at most one extra read from MPGS. Receiving one queues a single check job for the named attempt (unique per attempt while it waits or runs, so 20 redeliveries make one job), and only if the attempt belongs to this gateway. River requires a running job to count as a duplicate, so a hint that arrives while its attempt is being checked is dropped; that check is one MPGS read, and the last look below covers the rest. A job waiting to retry after an error does not count, so a hint during its backoff runs at once. The job reads the attempt when it runs and does what any reader would: `processing` and `requires_action` resume (the same `resume` the browser calls after the challenge), `capturing` reconciles, an ended attempt whose capture was sent is read again once (the planned rechecks an hour and a day later stay as they are), anything else does nothing.

**Fidraq owns finishing a payment.** A customer who passed 3-D Secure in their bank app and closed the page must still get their payment, with notifications on or off (off is the default). The per-minute sweep therefore queues the same check for every open attempt that expires within the next two minutes: one MPGS read per abandoned challenge, so the payment completes before the attempt expires. Notifications only make this faster.

**Gateway answers.** An answer that changes nothing writes nothing, so "still at the bank" never moves the attempt's version and never hides an answer another caller is bringing. A final answer (ready to charge, or failed) is a fact and applies to any open attempt, whatever version asked; a non-final answer applies only if nothing changed since it was asked, so an outdated challenge never replaces newer state. A late final answer carries the gateway data built for the version it was asked from; that is safe for MPGS, which uses nothing from it after authentication settles, and every new adapter must keep it so. Only the caller that moves the attempt into `capturing` sends PAY. Tests hold the browser's call while the job writes, and race many callers.

**Address.** `ReceiveGatewayNotification` in `fidraq.gateway.v1` (`POST /v1/gateways/{gateway_id}/notifications` on the API host), with the body as `google.api.HttpBody`, so each gateway adapter parses its own format and checks its own signature, and the next gateway adds an adapter, not an endpoint. It is served over REST by Vanguard, with no API key, behind two limits that run before any database work: a coarse one per sender address, high enough that MPGS, which sends every merchant's updates from a few addresses, never reaches it, and a tighter one per gateway and sender, so one busy merchant never uses up another's, a 64 KiB body cap and a 1.5-second limit (MPGS wants a 2xx within 2 seconds). Fidraq sends this address as `order.notificationUrl` on Initiate Authentication and on PAY, which overrides any URL in the merchant's portal, so the merchant never types a URL. Authenticate Payer refuses the field, but MPGS notifies the URL given on Initiate Authentication. The address is sent only when the gateway has a secret and `API_URL` is public https; otherwise MPGS is told nothing.

**Secret.** MPGS signs nothing; it sends the merchant's 32-character portal secret in `X-Notification-Secret`. The merchant pastes it in the dashboard (owners and admins, `SetGatewayNotificationSecret`); it is encrypted like gateway passwords, bound to the gateway id, compared in constant time, never logged or returned, and a test checks the logs. A gateway without a secret accepts nothing. A wrong secret answers 401, an unknown gateway 404, and a deleted gateway 200, so MPGS stops retrying. A body that carries the right secret but cannot be read is answered 200 and ignored, so MPGS does not retry it twenty times. One portal secret is shared by every system on that MPGS merchant, so the dashboard warns that Generate New Secret breaks the others.

**State.** Each state the gateway shows is a claim, and each claim needs its own evidence, scoped to the secret saved now. `needs_public_url` comes first: `API_URL` is not a public https address (the same check as webhook URLs), so nothing else matters yet. `not_set_up`: no secret. `refused`: a wrong-secret notification that names an attempt of this gateway arrived after the last good one; attempt ids are random, so a stranger who knows the gateway id cannot turn a working gateway to refused and push the merchant to generate a new secret. `missing`: a payment succeeded after the secret was saved, or after the last notification, and no notification followed within 10 minutes; MPGS makes a transaction for every successful PAY and notifies it, and 10 minutes covers its first three delivery tries (10 seconds, 30 seconds, 2 minutes) and the 85 seconds the sandbox took in our probe. This is reasoned from MPGS's retry schedule, not measured for PAY notifications; the e2e test records how long its PAY notification took, and the grace follows that measurement if it ever comes close. The evidence window starts a minute after the last received time, because that time is written at most once a minute and a capture inside that minute cannot be judged. Quiet time is never evidence, and a capture MPGS refused made no transaction, so neither counts. `waiting`: a secret and nothing yet. `receiving`: a good notification since the secret was saved. The last received and refused times are columns on the gateway, written at most once a minute; the throttle also keeps the endpoint from queueing behind the share lock every new attempt takes on its gateway. Saving a new secret clears both, a check keeps them empty without a secret, and each write names the secret's save time it was checked against, so a request checked against the old secret marks nothing for the new one. The `missing` evidence is one indexed query per gateway with its bound computed in Go. The e2e test pays with a 3-D Secure card through the sandbox on a public tunnel and waits for `receiving`.

### 6.9 Errors

An alert in v0.1 is an error-level log line with a fixed `alert` field and the ids involved (for example `alert=capture_unresolved attempt=att_...`), so any log tool can notify on it. A log line alone wakes nobody, so alerts also reach people in two ways:

- The operator, whoever runs Fidraq (us for hosted Fidraq, the self-hoster otherwise): when the optional `ALERT_WEBHOOK_URL` setting is set, each alert is also POSTed there as JSON (`{"alert": "capture_unresolved", "message": "...", "attempt_id": "att_...", "account_id": "...", "support_code": "...", "at": "..."}`), which Slack, Discord, Telegram bridges or any small script can receive. Raising an alert only queues a River job (`alerts.deliver`, given 5 seconds to queue); the job POSTs with a 10-second timeout and River retries it with backoff, up to 10 times, until the webhook answers 2xx. So an alert never slows a payment down, and a webhook that is down for a while still gets every alert. The same alert about the same attempt or gateway is delivered at most once an hour, so a bank outage that fails every reconcile try wakes a person once instead of hundreds of times; every occurrence is still in the log. An alert raised inside the unit of work (6.3) is raised only after its transaction commits, so a change that rolled back never alerts. If even the queueing fails, a separate log line says so (with `undelivered_alert`, not `alert`, so a log tool pages once) and the alert is only in the log. Alerts are not events: they go straight to the operator's webhook and never through the events outbox (10).
- The merchant: a payment whose attempt has been `capturing` for over an hour shows "Needs attention: we are confirming this payment with your bank" on its page and in the payments list. It is read from `capturing_at`, so it needs no column of its own.

Alerts fire for: an attempt `capturing` for over an hour, a payment that turns up after its attempt ended (6.7, `capture_after_end`), a gateway that reports a payment before capture (6.3, `paid_before_capture`), a gateway response that does not match its request (`gateway_mismatch`), a capture MPGS refused without processing (`gateway_rejected`), an unexpected `ERROR` or unreadable answer from MPGS (`gateway_unexpected`), a gateway with routes failing its check (6.10, `gateway_check_failed`), an active gateway losing a currency in a check (6.10, `gateway_currency_lost`), and internal errors. An MPGS `ERROR` with cause `SERVER_FAILED` carries a `supportCode` ("Please contact customer support quoting the support code"); the alert line includes it, so it can be handed to the bank without digging through the request log, where it is also kept.

Roles grant permissions, and payments asks for a permission, never a role, so the table below can change (or become custom roles, or restricted API keys) without touching payments. It lives in `internal/identity/permissions.go`:

| Permission | Owner | Admin | Member |
|---|---|---|---|
| View payments, sessions, links, gateways, domains | yes | yes | yes |
| Manage payments (sessions, links, canceling) | yes | yes | yes |
| Manage gateways | yes | yes | no |
| Manage payment method domains | yes | yes | no |
| Read raw gateway requests ("Debug requests") | yes | yes | no |

Owner and admin are the same today; they part when team management and billing arrive.

A payment decline is not an error: `CreateAttempt` returns the attempt as `failed` with its failure code. Errors mean the request itself did not work.

When `CreateAttempt` is refused because another attempt is active, the `ErrConflict` carries that attempt, so the client can show it without another call. Stripe's errors do the same with the `payment_intent` they concern ([Errors](https://docs.stripe.com/api/errors)).

| Service error | Connect code | HTTP | Example |
|---|---|---|---|
| `ErrInvalid` | `invalid_argument` | 400 | bad amount, unknown currency |
| `ErrNotFound` | `not_found` | 404 | unknown id; also used for another account's or environment's ids, so nothing leaks |
| `ErrConflict` | `failed_precondition` | 400 | already paid, session expired or canceled, cancel while capturing, canceling a session's intent directly |
| `ErrIdempotencyMismatch` | `already_exists` | 409 | the same idempotency key with a different request |
| `ErrUnauthenticated` | `unauthenticated` | 401 | |
| `ErrRateLimited` | `resource_exhausted` | 429 | too many attempts on an intent, too many calls from one IP or session (5.11) |
| `ErrGateway` | `unavailable` | 503 | the gateway is down before anything was charged |
| anything else | `internal` | 500 | our bug; it alerts |

`transport/apierr` does this mapping for every API, following [AIP-193](https://google.aip.dev/193). Every error carries:

- an `ErrorInfo` with a stable reason in UPPER_SNAKE_CASE (`AMOUNT_TOO_PRECISE`, `SESSION_CANCELED`), the domain `fidraq.com`, and the values the message needs as metadata (`{"currency": "BHD"}`). Clients decide on the reason, never on the text. Reasons are only ever added, like failure codes; they are Go constants in `internal/pkg/reason`, and the services return them (`payments.Error` holds the kind, the reason, its values and the cause).
- a `LocalizedMessage` in the caller's language, chosen from `Accept-Language` (Arabic or English for now; anything else gets English). The middleware also answers `Content-Language` and `Vary: Accept-Language`. The dashboard sends the language the user picked, not only the browser's.
- the plain `message`, always in English, for developers and logs.
- for a request that breaks its proto rules, a `BadRequest` naming every bad field, each with its own reason (`FIELD_REQUIRED`, `FIELD_PATTERN`, ...) and localized message. `protovalidate` rule ids map to reasons; a test walks every rule our protos declare, including the extra ids a rule can report (`string.uuid_empty`), and fails if one has no reason.

The messages live in `internal/i18n/locales/en.toml` and `ar.toml`, one per reason. Counts use CLDR plural forms ([plural rules](https://cldr.unicode.org/index/cldr-spec/plural-rules)): two in English, six in Arabic (zero, one, two, few, many, other), so "10 attempts" and "11 attempts" read correctly in Arabic. Values that are themselves words (an environment, a payment method) are translated too. Tests read `reason.go` and check that every reason has a message in every language and nothing else, that every language uses the same placeholders, that the plural forms are exactly CLDR's, and that every reason is used, and that each place in the code that writes out an error's values (the large majority) passes exactly the ones its message needs. A message that still cannot be filled at run time falls back to a generic reason and logs `alert=untranslatable_error`, so a caller never sees a placeholder.

Nothing internal leaks: the reason and its values are chosen by the code that refuses the request, and the cause (a gateway's refusal, a parse error, SQL) goes only to the logs. An unknown error is `INTERNAL`, logged with `alert=internal_error` and the full cause. A caller that hangs up (`context.Canceled`) is `canceled` and a call that runs out of time is `deadline_exceeded`; neither alerts, since a closed tab is not our bug. A gateway timeout still counts as the gateway's (`unavailable`), because the known kinds are matched first.

A failed gateway check is stored as its reason code (`check_error` holds `GATEWAY_CREDENTIALS_REFUSED`, not a sentence), so the dashboard shows it in each viewer's language: `Gateway` returns `check_failure_reason` and `check_failure_message`.

The sign-in email is localized the same way: Arabic (right to left) or English from the request's language, with an HTML and a plain-text part, the code in the subject, and the code's lifetime said with the right plural.

Two errors carry a detail, so a client acts without another call: the active-attempt conflict carries the attempt (`fidraq.checkout.v1.ActiveAttempt`), and a failed gateway check carries the saved gateway and the reason to show (`fidraq.dashboard.gateway.v1.GatewayCheckFailed`, 6.10). A test checks that every stored status and enum has an API value, so adding one without its mapping fails `mise run check`.

### 6.10 Gateway service

A fifth door in the payments context, used by the dashboard to connect a merchant's gateway: `GatewayService` in `internal/payments/interfaces.go` (create, get, list, update to rename or rotate the password, activate, deactivate, soft delete, refresh capabilities; the API splits update into `UpdateGateway` for the name and `SetGatewayPassword`, 6.4.1), built in `gateways.go`. Callers pass the user, and every call checks the user is a member of the gateway's account; another account's gateway is `ErrNotFound`.

The adapter has one method used only here, `Capabilities`; for MPGS it is Payment Options Inquiry, a `POST` (a `GET` is refused as "Request does not match any supported operation"). `adapters.go` turns a stored gateway into an adapter for the core and for this service: it decrypts the password, builds the gateway's client on an HTTP client wrapped in the request recorder (30-second calls), and hands it to the adapter.

Connecting a gateway:

1. The merchant enters a name, the MPGS host (for example `credimax.gateway.mastercard.com`), the merchant id and the API password. The host must be a Mastercard Gateway host: `{bank}.gateway.mastercard.com` (Credimax's sandbox) or `{region}-gateway.mastercard.com` (Mastercard's "Get Started" guide gives `https://[region]-gateway.mastercard.com/api/rest/version/[version]/...`). This is the same choice integrations usually make: the provider's domain is part of the integration (Spreedly's MPGS integration takes a region, not a URL). Any other host, an IP or a port is refused before anything is sent, for two reasons: the checkout page loads the gateway's card-form script from this host, so a host the merchant controls would run their code on our checkout; and the server would call any address it is given, which could be used to probe internal machines. The rule is checked again each time a stored gateway is turned into an adapter, so a stored host that does not pass is never called. No bank is known to run MPGS on its own domain; if one turns up, a server setting for extra hosts is added then, tested against that host.
2. The gateway is saved inactive, with the password encrypted. It needs an id so its verification call is logged in `gateway_requests` like any other gateway-level call. If verification then fails, the gateway stays as an unverified row with the reason; the merchant fixes it with a new password (update) or checks again. Connecting the same merchant (type, host and merchant id) again in the same environment is `ErrConflict`, enforced by a unique index, so retries never pile up copies.
3. Verification calls `Capabilities` with API version 100. A wrong password, a wrong host or a bank that does not support version 100 gives a clear error and the gateway stays inactive. A refused password is `ErrInvalid`; a gateway that could not be reached, or that failed in some other way, is `ErrGateway`, since trying again may work. On the sandbox a wrong password, or a merchant id MPGS does not know, is HTTP 401 with `INVALID_REQUEST` and "Invalid credentials." (the adapter returns `gateway.ErrInvalidCredentials`), so the setup screen says "check the merchant id, password and host". A host nothing answers on says "could not reach"; any other refusal says the host may not support version 100. Success stores `capabilities` and `capabilities_checked_at`.
4. Activation ("Make active"), if the latest check passed. Activating routes every currency the gateway accepts (its checked capabilities, keeping only ISO 4217 currencies) to it, moving each of them off whichever gateway had it; a gateway that accepts none is `ErrConflict` (`GATEWAY_TAKES_NO_CURRENCY`). Deactivating removes its routes, so its currencies take no payments until another gateway is activated. A gateway is "active" when it has at least one route; the API shows its `routed_currency_codes`.

Routes change only inside one transaction that first locks every gateway of the account and environment (`FOR UPDATE`, in id order so two of them never deadlock), so two activations at once cannot leave a currency on two gateways or on none, and every gateway that gains or loses a currency gets a new `update_time`. When a check finds that an active gateway now accepts more or fewer currencies, its routes follow: a currency it dropped is removed and alerts (`gateway_currency_lost`), since its payments stop until another gateway takes it, and a new one is routed to it only if no other gateway has it. A check that passes but lists no currency at all changes no route and alerts: an empty answer is far more likely a glitch at the bank than a merchant who suddenly takes nothing, and a bank glitch should not switch payments off. Activating asks before it moves a currency off another gateway, naming what moves and from where. Inserting an attempt takes a share lock on its gateway and then, in a separate statement, checks that the gateway still takes the intent's currency (`GATEWAY_INACTIVE` otherwise). The check must be its own statement: at read committed, a condition inside the locking statement would be evaluated on the snapshot taken before the lock wait, and miss a deactivation that committed meanwhile.

This is the first step of routing (10): one gateway per currency, chosen by the merchant. Capability filtering, priorities and failover build on the same table.

Rules that keep payments in flight safe:

- An attempt always uses its own gateway (`attempt.gateway_id`). Activating, deactivating or deleting a gateway only changes which gateway new attempts use; an attempt in 3-D Secure or capturing finishes on its gateway, and reconcile still finds it.
- A gateway's identity never changes: its type, host and merchant id are fixed. A different MPGS merchant is a new gateway. Only the password can be rotated, and rotating it verifies again before anything is written: a refused password changes nothing, not even a new name sent with it, and the old password keeps working. Rotating does not need the old password, so a gateway whose stored value cannot be decrypted can still be given a new one.
- A check takes up to 30 seconds, and another change can land meanwhile. So every write after a check (verified, or check failed) only applies if the stored password is still the one that was checked (`WHERE secret = <the checked value>`); otherwise the call is `ErrConflict` ("the password changed while it was being checked"), or `ErrNotFound` if the gateway was deleted meanwhile, and writes nothing. Each write touches only its own columns: a refresh writes capabilities and the check result, never the password or the name; a rotation writes the password, and the name only if one was sent (both in one transaction). Without this, a refresh that started before a rotation would put the old password back, a rename made during a check would be undone, and of two overlapping rotations the earlier one could win.
- Only a verified gateway that is not deleted can take a route (a foreign key, 4).
- Delete is soft: the row stays, so history and attempts in flight still resolve it.
- The password is never returned by the API (only whether it is set) and never logged (header values are not logged). It is encrypted with AES-GCM, with a key version byte at the start of the stored value so the encryption key can be rotated later; a value whose key version the server does not have is a loud error. The key version and the gateway id are bound into the encryption (GCM associated data), so a stored value copied onto another gateway does not decrypt. The key is the `ENCRYPTION_KEY` setting (base64, required at startup).

Capabilities are checked again by a "refresh" button and by a daily job (6.11), always with the stored password. A check that fails, or a stored password that can no longer be decrypted ("the stored password cannot be read; set it again"), sets `check_failed_at` and `check_error` (a reason code, shown in the viewer's language, 6.9) and leaves everything else alone: the gateway keeps its last capabilities and its routes, because a bank outage should not switch payments off. But it alerts (`gateway_check_failed`) when the gateway has routes, since payments through it will fail until someone fixes the password, and a gateway whose latest check failed cannot be activated. The next check that passes clears both fields.

### 6.11 Jobs

Background work runs on [River](https://riverqueue.com), a job queue in Postgres, so a job is queued in the same transaction as the change that needs it and nothing else has to run. River is shared plumbing like the pool: one `river` schema and one client in the server, but each area owns its jobs. A job's kind starts with its area (`payments.attempts_reconcile`), its worker lives in the area's package, and each area has its own queues (`payments_default`, `payments_gateway`; River does not allow dots in queue names), so a slow bank never holds up another area's jobs.

Payments gets an insert-only River client, which it uses to queue jobs; the server builds the client that works them, with every area's workers and periodic jobs, and starts it with the HTTP server. Periodic jobs run only on the elected leader, so several pods never sweep twice. On shutdown the server stops taking requests and stops the job runner at the same time, within 25 seconds (inside Kubernetes' default 30-second grace period): running jobs get 15 seconds to finish, then River cancels them and they are retried. A job left marked running by a killed pod is rescued after 5 minutes. The database pool defaults to 30 connections, enough for the workers and requests together, unless `pool_max_conns` is set in `DATABASE_URL`. A middleware gives every job a logger carrying its kind, id and try, and the alert sender, so a job logs and alerts like a request does.

| Job | When | What it does |
|---|---|---|
| `payments.attempts_reconcile_due` | every minute | queues `payments.attempts_reconcile` for each attempt `capturing` for over a minute |
| `payments.attempts_reconcile` | queued by the above, on `payments_gateway` | asks the adapter (`Status`) and settles the attempt (5.2); retried with backoff while the gateway cannot answer |
| `payments.attempts_watch_capture` | an hour after an attempt starts capturing, queued in the same transaction | alerts `capture_unresolved` if the attempt is still `capturing` |
| `payments.attempts_recheck_capture` | an hour after a sent capture ends `failed`, queued in the same transaction; then once more a day after the failure | reads the capture again; alerts `capture_after_end` once if it turned up, never changes the attempt (6.7) |
| `payments.expiry_due` | every minute | queues `payments.sessions_expire`, `payments.attempts_expire` and `payments.attempts_fail_stuck` for the sessions and attempts past their time (5.6) |
| `payments.gateways_refresh_due` | daily at 03:00 UTC, so deploys neither repeat nor delay it | queues `payments.gateways_refresh` for each gateway with routes, which runs the same check as the dashboard's refresh button (6.10) |
| `identity.cleanup` | hourly and at start, on `identity` | deletes ended sessions, expired sign-ins, and sign-in emails and wrong codes older than an hour, in one transaction |
| `alerts.deliver` | when an alert is raised, on `alerts` | POSTs the alert to `ALERT_WEBHOOK_URL` (6.9); only registered when that setting is set |

A job queued per row is unique by its arguments while it is waiting, running or retrying, so a sweep that runs again before the last one finished queues nothing twice, and a job that finished or used up its tries is queued again by the next sweep if its row is still due. Sweeps page through every due row (by time, then id), so rows that cannot move yet never hide newer ones. Every job only acts through the same core functions and locked unit of work as the services, and checks the row again under its locks, so a job that runs late, twice, or after a customer already acted changes nothing. A row gone before its job ran (a deleted gateway) ends the job quietly. Gateway calls run on `payments_gateway`, with few workers, so a backlog never floods the bank.

### 6.12 Observability

khazina speaks [OpenTelemetry](https://opentelemetry.io) for everything, so each operator picks their own tools and nothing is bundled. With no settings it writes JSON logs to stderr and serves Prometheus metrics on the admin port, and nothing else runs. Every other choice is a standard `OTEL_*` setting.

| Signal | Always | Optional |
|---|---|---|
| Logs | JSON on stderr; with tracing on, lines logged for a request or job carry its `trace_id` and `span_id` | pushed over OTLP with `OTEL_LOGS_EXPORTER=otlp` |
| Metrics | Prometheus `/metrics` on the admin port | pushed over OTLP when an OTLP endpoint is set |
| Traces | none | exported over OTLP when an OTLP endpoint is set, or `OTEL_TRACES_EXPORTER` |
| Profiles | pprof on the admin port, taken on demand | none |

Logs stay on stderr even when they are pushed, because the process's own output is what survives a crash or a slow log backend: an agent (Grafana Alloy, Promtail, the cluster's collector) ships it to Loki and retries, and khazina never waits on it. Pushed logs can miss the last lines before a crash; stderr never does. Pushing logs is opt-in by name, not turned on by setting an endpoint, so an operator who runs an agent and sets the endpoint for traces does not get every line twice.

**Admin port.** `ADMIN_ADDR` serves `/metrics`, `/livez`, `/readyz` and `/debug/pprof/`. Profiles and metrics show internals, so it listens on `127.0.0.1:9464` by default (9464 is the port OpenTelemetry uses for Prometheus scraping). The container image sets `:9464` so Prometheus and the kubelet can reach it inside the cluster; never publish it to the internet. `/livez` answers while the process runs. `/readyz` answers once the server is listening and fails as soon as shutdown begins. Neither checks Postgres: every pod shares the same database, so pulling or restarting pods during a database outage or a full pool turns a slowdown into a full outage and fixes nothing; the database shows on the metrics instead. A load balancer only notices `/readyz` at its next probe, so the Helm chart adds a `preStop` pause that keeps the server answering until it has. The public port keeps a plain `/health` for load balancers and tunnels.

**Traces.** Spans are created at the edges, so business code never mentions tracing: one per HTTP request (named after its route), one per RPC, one per SQL query (named after its sqlc query, such as `LockPaymentIntent`, with the SQL text and never its parameters), one per bank call, and one per River job, linked back to the request that queued it. Every change to a payment tags its span with the `pi_` id and environment, and bank calls add the `att_` and `gw_` ids, so a payment's whole story can be found by its id. Bank call spans record only the bank's origin, never the path, which holds the merchant id. A `traceparent` header from the internet never becomes our trace: with tracing off nothing reads it, and with tracing on public requests start their own trace and only link to the caller's. Our trace headers are never sent to the bank.

**Business metrics** are counted in one place: the unit of work (6.3), after its transaction commits, from the status change itself, the same moment that later writes events (8.5). A change that rolled back is never counted. They carry no account or payment ids, which would overwhelm any metrics store; those belong in traces and logs. With tracing on, exemplars attach a trace id to samples, so a spike on a chart opens the trace behind it (Prometheus needs exemplar storage turned on to keep them).

| Metric | What it answers |
|---|---|
| `fidraq.payments.attempts` by `outcome`, `environment`, `payment_method` | are payments going through |
| `fidraq.payments.failures` by `code` | why they fail |
| `fidraq.payments.capture.duration` | how long the bank takes to confirm a capture |
| `fidraq.payments.captures.unresolved` | money waiting on the bank for over an hour, read from Postgres at each scrape with a one-second limit so a slow database never stalls `/metrics` |
| `fidraq.payments.authentications` by `method`, `result` | how 3-D Secure ends, including customers who abandon the challenge |
| `fidraq.alerts` by `kind` | what needed a person |

HTTP, RPC, database, pool, River and Go runtime metrics come from the instrumentation libraries under OpenTelemetry's standard names. Metrics are not a ledger: they live in memory and a crash can lose the last seconds, so anything shown to a merchant or used to count money (volume, success rates on the dashboard, a monthly SLA report) is read from Postgres, and later from the events table.

**Dashboards.** `deploy/helm/fidraq/dashboards/` holds two Grafana dashboards to import into your own Grafana: payments (success rate, money waiting, failure reasons, capture time, 3-D Secure, alerts) and system (requests, slow API calls, bank calls, the database pool, jobs, memory). Each panel answers one question. Fidraq never installs Grafana. In development, `mise run dev` and `mise run dev:public` always start Grafana's all-in-one image (Grafana, Loki, Tempo and Prometheus) on `localhost:3300`, load both dashboards, and run khazina pushing all three signals to it.

## 7. Alternatives considered

**Event-driven core.** Attempts would advance by publishing and consuming events. Decoupled and auditable, but capture needs strong consistency at that moment (row locks, the one-capture index, write-ahead), and an event bus makes those eventually consistent, adding ordering and duplicate problems exactly where a mistake charges twice. Chosen instead: a synchronous state machine for money and a transactional outbox for everything that reacts to money (webhooks, billing, Zoho). Revisit if the core is split across services.

**Microservices.** Separate services for checkout, payments and gateway adapters. Independent deploys, but network calls, no shared transactions, harder debugging, and self-hosters would run several services. Chosen instead: a modular monolith (one binary, bounded contexts as Go packages, dependencies in one direction).

**Card-specific attempt statuses** (`ready_to_authenticate`, `awaiting_authentication_result`, `ready_to_capture`). Precise for MPGS, but baked one provider's flow into an enum that is hard to change. Chosen instead: neutral statuses plus `next_action` and adapter-owned `gateway_data`.

**Deriving the gateway reference instead of storing it.** MPGS lets us choose the order id, so the attempt id is the order id and the reference could be computed when an attempt is read. It is stored on the attempt instead (`gateway_reference`), because reading it would then need the gateway's type on every attempt read, and gateways that assign their own ids (CyberSource) will fill the same column from their answers.

**VARCHAR with CHECK constraints for statuses.** Easy to change, but the list lives in two places (SQL and hand-written Go constants). Chosen instead: Postgres enums, where sqlc generates the Go types; removing values is hard, but statuses only grow.

**Logic reading the log.** The old code found the previous step's reference in the log of gateway calls. The attempt now holds the state; the log is for people and disputes.

**A business-level operations log** (operation type, transaction id, succeeded/declined/unknown per call). Every field chosen dragged a gateway concept into the core, and not every gateway has a transaction id per call. Chosen instead: an HTTP-level request log written by the transport, with no business fields; the business outcome lives on the attempt.

**Random transaction ids saved before each call.** Safe if saved in the same commit that sets `capturing`, but one more thing to get right. Deterministic ids need nothing saved.

**Prepared commands (thunks) for gateway calls.** They let the service log and save ids before sending. Replaced by the request recorder plus deterministic or searchable ids, which keep the same safety with less machinery.

**One name per role: "gateway" and "connector".** Two nouns for nearly one thing. Chosen instead: "gateway" everywhere in data and API (merchants say "payment gateway"; Spreedly uses it for every provider), and "gateway adapter" for the code.

**Parallel attempts per intent.** Several attempts could be open at once (two tabs both in 3-D Secure), and the intent's status would be a summary of them, with a priority rule and a `superseded` cancel when one succeeded. It handled an edge case nobody needs and was more complex than Stripe, whose intent has one try at a time. Chosen instead: one active attempt per intent, enforced by a unique index, with an explicit take-over for a second window.

**One links table with `max_payments` for one-time and reusable links.** One table covered both, but the limit had to be checked as a capture starts, under a lock on the link, which put links inside `transition` and needed a race of its own. Chosen instead: a one-time request is a checkout session, which already pays at most once, and links are reusable with no limit.

**One schema, with the membership join inside payments' queries.** No extra lookup per request, but payments' SQL knew identity's tables, so nothing stopped a payments query from reading users or sessions, and splitting the areas later would have meant rewriting every query. Chosen instead: a schema per area (4) and a `Scope` from identity.

**Relationship-based permissions (Zanzibar, as in SpiceDB or OpenFGA).** Fine-grained sharing ("this user may see this one link") across huge graphs, but it needs its own service and its own consistency model, and Fidraq's question is only "which role does this person have on this account". Chosen instead: roles mapped to permissions in one table in identity. Payments only asks for permissions, so moving to a relationship model later changes identity alone.

## 8. Risks and open questions

Every external fact this design relies on must come from the provider's official documentation, with a link. Anything not yet checked is marked unverified and is not built on until it is.

Facts already checked are stated where the design uses them, with their links (5.2, 5.8, 6.7, 6.8). This section lists only what is still open.

The MPGS facts this design relies on were run against the Credimax sandbox in December 2026, with the official test cards, and each result is written where the design uses it: authentication answers (6.8), PAY outcomes, the payer IP rule and MPGS's own double-charge refusal (6.7), not found (6.7), the `order.reference` limit (5.2), session reuse (5.8), challenges left alone and opened twice (5.9), card details and mada (section 4), a wrong password (6.10). Each of these is now a Go test against the sandbox, run with `mise run test:mpgs` (never part of `mise run check`, which needs no credentials): the MPGS client's tests in `internal/clients/mpgs`, the adapter's scenarios in `internal/payments/mpgs`, and real payments through the core in `internal/payments`. The adapter's scenarios also save MPGS's real answers (`-record`), each with the method and path it answered, with the merchant id and session keys replaced. The normal tests replay them through the adapter, and a call to any other method or path than the recorded one fails. The sandbox's 3DS emulator is not a real issuer, so how a bank's challenge page behaves (timeouts, second opens) is confirmed for the emulator only, and the design keeps a fallback for each.

Open, to ask the acquiring bank before going live with it:

- mada on Mastercard. On the Credimax sandbox (a Bahraini merchant, BHD) a mada Mastercard card gets `AUTHENTICATION_NOT_SUPPORTED`, which 6.8 refuses, while mada Visa authenticates normally and mada-only cards are not accepted at all for BHD. A Saudi acquirer will route mada differently. If mada Mastercard cards cannot run 3-D Secure there, refusing them would refuse a large share of Saudi debit cards, and the per-merchant setting to accept unauthenticated payments (6.8) moves into v0.1.

Accepted, handled by the design:

- Bank-hosted MPGS instances may not support API version 100; the gateway's verification checks it on connect (6.10).
- The gateway itself unavailable for a long time: attempts stay `capturing`, reconcile retries with backoff, and the check scheduled an hour after the capture started alerts a person (6.7, 6.11).
- Exact request and response shapes are settled with the protos (rollout step 5).
- Refunds and voids done in the bank's portal are invisible to Fidraq in v0.1: the payment still shows as succeeded. Refunds in Fidraq (section 10) fix this.

Later, before the feature that needs them:

- Apple Pay (v0.1.1): merchant certificates and domain verification; whether each bank enables wallets on the merchant's MID.
- Co-badged cards (mada, Benefit with Visa or Mastercard): which network is used is often decided by the acquirer; the checkout may need separate buttons for local networks.
- Unverified: how Benefit, KNET, BenefitPay and STC Pay work. Everything said about them in section 10 is general knowledge and must be checked against their official docs before any adapter is designed.
- PCI DSS: card data only ever enters the gateway's hosted fields, which keeps scope small but not zero. Hosted Fidraq serves the page around those fields, so it is a service provider (at Visa Level 2, under 300,000 transactions a year: a yearly SAQ D for service providers and quarterly ASV scans); merchants using it fill SAQ A, whose v4.0.1 eligibility asks that their pages are protected against script attacks ([PCI SSC FAQ](https://pcisecuritystandards.org/faq/articles/Frequently_Asked_Question/how-does-an-e-commerce-merchant-meet-the-saq-a-eligibility-criteria-for-scripts)). Also unverified: which SAQ a self-hosting merchant, or a merchant's own page using `fidraq.js`, falls under when the page that mounts MPGS's hosted fields is served by the merchant (SAQ A or the larger SAQ A-EP). Unverified against the official SAQ documents; read them and ask Credimax what they require before hosted Fidraq or `fidraq.js` goes live. PCI SSC forbids claiming "PCI compliant" or showing compliance logos ([FAQ](https://www.pcisecuritystandards.org/faq/articles/Frequently_Asked_Question/Does-PCI-SSC-provide-a-PCI-DSS-Compliant-logo)); the proof is an Attestation of Compliance shared on request.

## 9. Rollout

Migrations run when khazina starts, so the same release works on one server or many pods with no separate step to forget. All of them run under one Postgres advisory lock: when several pods start together, the first migrates and the rest wait, then find nothing to do (two servers starting together on an empty database used to fail on a duplicate key inside River's migrations). Our own small runner applies each `*.up.sql` file and records its version in one transaction, so "applied" and "recorded" can never disagree: a pod killed part way either committed both or neither, even when Postgres keeps running the file after the pod is gone. golang-migrate was dropped for this, because it marks a version dirty in one step and clean in another, and a killed pod leaves that mark behind for a person to clear. The table keeps golang-migrate's shape (`version`, `dirty`), so its CLI still makes new files and rolls back in development. A test refuses `BEGIN`, `COMMIT`, `VACUUM` and anything `CONCURRENTLY` in a migration, since none of them can run inside the transaction. A database newer than the build is left as it is rather than refused, so a rollback or an old pod restarting mid-rollout still starts; that is why every migration must keep the previous release working (add, then use, then remove, in separate releases). A stop signal during migrating cancels it, which rolls back the file in progress. `khazina migrate` still exists to migrate without serving. River's own tables are installed with River's migrator (`rivermigrate`) in the same step. River tracks its migrations in its own `river_migration` table, separate from ours, so the two never interfere ([River migrations](https://riverqueue.com/docs/migrations)). River supports a separate Postgres schema, but it stays in the default schema with everything else.

Adding an enum value (`ALTER TYPE ... ADD VALUE`) and the first use of that value go in separate migrations: Postgres does not allow a new value to be used in the transaction that added it ([ALTER TYPE](https://www.postgresql.org/docs/current/sql-altertype.html)).

`main` keeps the old system working and serves as the reference and demo. The rewrite happens on `schema-redesign` in small commits, each building and passing its own tests; old code is deleted as new code replaces it. The branch merges when the end-to-end tests pass again.

The design ships in two releases. v0.1.0 is everything here except Apple Pay (5.7), which waits on Apple's merchant certificates and the bank enabling wallets on the merchant's MID (section 8). v0.1.1 adds Apple Pay in its own pull request, from this same design.

Tests exercise real behavior, not mocks, in four layers:

- Integration tests on a real Postgres (the throwaway database `mise run test` already starts): services, `transition`, locks and races. Most tests live here.
- The payments tests never touch MPGS. They run on the fake gateway adapter (step 3), which can approve, decline, time out after sending, or crash mid-call. A test holds the fake to reality: for each fake outcome the sandbox can also produce (approved, declined, challenge then approved, challenge failed or cancelled, not found, capabilities, wrong password), the fake must return the same step (status, next action, failure, authentication) or the same error as the MPGS adapter returns for the recorded sandbox answer. The other recorded failures (timed out, expired card, acquirer error and so on) differ only in their failure code, which the core does not act on; the adapter's own tests cover their codes. The core knows only the `GatewayAdapter` interface, so the same tests hold for every gateway added later.
- Each gateway adapter has its own contract tests against that gateway's sandbox, run on demand with credentials (for MPGS, the facts in section 8 turned into Go tests). If the provider changes behavior, a contract test fails before production does.
- Playwright end-to-end tests: a real browser, a real 3-D Secure challenge, the whole flow.

1. Schema
2. Queries and sqlc
3. Gateway adapter interface, the request recorder and the MPGS adapter, plus the gateway service (connect, verify, activate). Also a fake adapter, Go only and used by tests, that can be told to misbehave: answer after the timeout, never answer, decline, or report "not found" and then "approved". The money-safety tests in step 4 run on it.
4. `transition` and the money-safety tests (two captures racing, two tabs on one session)
5. Services
6. Checkout pages (templ, one component per action), prefixed public ids and the limits (5.11)
7. River: reconcile with its later re-checks, expiry, and the daily capabilities refresh
8. Dashboard: payments list and detail, payment requests, links, gateway setup
9. End-to-end tests: update the existing three, add declined, failed OTP, link, two tabs
10. Tag v0.1.0
11. Apple Pay (5.7), then tag v0.1.1

## 10. Designed for later

None of this is in v1. Each item is additive: new enum values, new tables or new columns, never a change to what v1 builds.

- **Routing.** A gateway declares capabilities (card brands and currencies from MPGS's Payment Options Inquiry; Apple Pay and recurring detected by testing), plus a priority. The router builds on `gateway_routes` (6.10): it filters gateways by capability, skips unhealthy ones (circuit breaker) and picks by priority. A saved card always goes to the gateway that holds its token. Declines and `unknown` outcomes are never retried on another gateway. Bank splits (a recurring MID, a MID per currency) are several gateways in one account, never several accounts.
- **Payment links with a limit** (sell exactly N). The link reserves a slot when it opens a session: `Links.Open` locks the link and counts its sessions that are complete or still open, and an expired session frees its slot, like a ticket hold. Each session pays at most once, so the link can never exceed its limit, and `transition` still never touches links. Limited links use a short session expiry so abandoned holds free up quickly.
- **Session modes.** Sessions gain `mode` (`payment`, `setup`) with one foreign key per mode and a check that exactly the right one is set, never a polymorphic id; existing rows become `payment`. Merchants with their own order system skip sessions and drive an intent with a per-intent client secret, through the same payment element.
- **Apple Pay and Google Pay domains.** Payment method domains (5.13) gain an `apple_pay` and a `google_pay` status, and a `:validate` method that checks the domain serves the wallet's file before telling the wallet about it.
- **Local networks and co-badged cards.** mada works through MPGS as a card brand. Networks that need their own gateway (Benefit, KNET) appear as separate payment methods in the checkout, so the customer's button choice is the routing decision.
- **More gateway adapters.** STC Pay and BenefitPay (approval in an app or by OTP), redirect-based gateways (Benefit, KNET), BNPL (needs an `authorized` status). Each one adds enum values and an adapter; attempt statuses, `next_action`, `gateway_data` and `payment_method_details` already cover them.
- **Saved cards and recurring payments.** `payment_methods` (the card, gateway-neutral) → `payment_method_tokens` (one per gateway that stored it) → `mandates` (permission for future charges: one per subscription, created by a customer-present payment with 3-D Secure and used by merchant-initiated charges on the same gateway; the MPGS adapter maps a mandate to an MPGS "agreement"). Saving a card without charging it is a `setup_intents` flow, named after Stripe's SetupIntent: the same state machine style as payment intents, ending in a saved payment method and a mandate. Attempts gain `payment_method_id`, and `mandate_id` for charges made without the customer present; intents gain `setup_future_usage` for a "save this card" checkbox during a payment. `payer_ip` and `payer_user_agent` become nullable for charges without a customer present. Saved cards need someone to save them for, so a `customers` table arrives with them, created by the merchant through the API, with a nullable `payment_intents.customer_id`. It goes on the intent, not the session, because an intent is what is owed and saved-card charges have no session. The contact details on sessions stay as they are: a snapshot of what was entered on that page, never merged into customers.
- **Notification history.** Notifications are hints (6.8.1) and drive no transition themselves, so v0.1 keeps only the last received and refused times. A `gateway_notifications` log beside `gateway_requests` can come with a gateway whose callbacks carry state that cannot be read back, and the dashboard would show both in one timeline.
- **Local webhook testing.** Webhooks reach only public addresses, so a merchant testing on a laptop needs a tunnel. A CLI that forwards events, like Stripe's, could come later.
- **Refunds and voids** as one `refunds` table; the intent stays `succeeded`. The merchant only asks for a refund, and the adapter picks how: a void before the payment settles (cheaper, and the charge disappears from the customer's statement), otherwise a refund. Stripe works the same way: "Refunds issued shortly after the original charge appear in the form of a reversal instead of a refund" ([Refunds](https://docs.stripe.com/refunds)). MPGS: "Typically voids will only be successful when processed not long after the original transaction" ([Void](https://credimax.gateway.mastercard.com/api/documentation/apiDocumentation/rest-json/version/100/operation/Transaction%3a%20%20Void.html)). Same safety as capture: deterministic transaction ids, the state written before the call, reconcile for unknown outcomes, and never a refund after a void whose outcome is unknown.
- **Emails.** A receipt for the customer and a "you were paid" notification for the merchant, sent by River jobs from the outbox events above.
- **A test gateway.** The fake adapter from the tests (section 9) offered as a gateway type in the test environment, so a self-hoster can try a full payment without any bank credentials. It adds a `gateway_type` value.
- **API niceties.** Updating metadata after creation; `cancel_url` on hosted sessions if shops ask for it; a "customer chooses the amount" link.
- **Billing** as its own context: plans, subscriptions, invoices and dunning, calling payments under the rules in 6.5. Invoices in Saudi Arabia must be ZATCA-compliant, so issuing them stays with Zoho or a properly integrated billing module.

