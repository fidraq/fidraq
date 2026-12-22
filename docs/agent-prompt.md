Integrate Fidraq payments into this app.

- API: REST and JSON at https://api.fidraq.com (or the self-hosted API address). The OpenAPI description is at https://docs.fidraq.com/openapi/payments-v1.yaml and every guide is listed at https://docs.fidraq.com/llms.txt. Read them instead of guessing field names.
- Auth: the secret key from the FIDRAQ_SECRET_KEY environment variable, sent as "Authorization: Bearer <key>". Use a test key (sk_test_...) until told otherwise. Never put the key in browser code, a mobile app, logs or the repository.
- Flow: on checkout, the server calls POST /v1/checkoutSessions with amount (a decimal string such as "150.00"), currencyCode, description and returnUrl, then redirects the customer to the session's url. Make a new Idempotency-Key (a UUID) for each checkout attempt, save it with the pending checkout before the call, and send the same key when retrying that call, so a retry never makes a second session. Never reuse it for another attempt or another kind of create.
- Confirmation: never mark an order paid because the customer reached returnUrl. Mark it paid when a signed checkout_session.completed or payment_intent.succeeded webhook arrives, or after GET /v1/checkoutSessions/{id} shows paymentIntent.state STATE_SUCCEEDED.
- Webhooks: verify every delivery with the Standard Webhooks scheme using the endpoint's whsec_ secret from the FIDRAQ_WEBHOOK_SECRET environment variable, reject timestamps more than five minutes old, and skip event ids already handled. After downtime, catch up with GET /v1/events?afterEventId=<last handled id>.
- Errors: decide on details[].reason from the ErrorInfo detail, never on the message text.
- Tests: use the test key and the gateway's test cards.
