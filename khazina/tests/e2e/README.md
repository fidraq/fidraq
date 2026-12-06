# e2e tests

Runs a real card payment against the MPGS test gateway. Khazina and Postgres are started in Docker and exposed through a public https address from a Cloudflare quick tunnel (`cloudflared`, installed by mise, no account needed). The address has to be public: after 3-D Secure the bank's page sends the browser back to the checkout, and Chrome refuses to let a public page send it to `localhost`. Khazina sends MPGS the payer's IP only when it is public, and MPGS blocks datacenter addresses, which CI runners on Azure have. So the tunnel points at a small local proxy (`fixtures/edge.ts`) that plays the part a CDN plays in production: it forwards every request to khazina and reports the payer as `8.8.8.8` in `X-Forwarded-For`. Khazina trusts that proxy through `TRUSTED_PROXIES`, exactly as it trusts a real CDN, so the production code reads the client IP unchanged. The setup spec checks that khazina really sees `8.8.8.8`.

The tunnel address is public, so the edge also locks it. Each run makes a random key, and the edge answers `404` to any request that doesn't carry it, so someone who learns the address mid-run reaches nothing. The test browser adds the key only on requests to the tunnel, and the Node helpers add it to their calls. The key dies with the run.

Tests run one at a time (`workers: 1`) because they share one database. Every browser reaches khazina as the same payer (`8.8.8.8`), while in production each customer has their own address, so the e2e khazina allows 600 checkout calls a minute instead of the default 30; otherwise a fast runner trips the per-IP limit and the tests fail on our own 429. The limiter itself is covered by the Go tests. Khazina's `CHECKOUT_URL` is the tunnel's address, so every checkout URL it builds goes through it, while the Node helpers call the edge directly on `127.0.0.1` and never depend on the tunnel. Setup waits until the public address answers with the edge's own `404`, so a run never starts before Cloudflare routes to us; `logs/tunnel.log` shows what cloudflared said.

Put your MPGS test merchant credentials in `mise.local.toml` at the repo root
(`mise run setup` creates it), then from the repo root:

```bash
mise run test:e2e
```
