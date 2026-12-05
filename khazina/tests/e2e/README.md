# e2e tests

Runs a real card payment against the MPGS test gateway. Khazina and Postgres are started in Docker and exposed through a public https tunnel. The tunnel is there for the payer's IP address: khazina sends MPGS the customer's IP with every payment, and MPGS blocks payments from private addresses like `127.0.0.1` or Docker's. The tunnel alone is not enough: MPGS also blocks datacenter addresses, and CI runners are Azure machines. So the tunnel points at a small local proxy (`fixtures/edge.ts`) that plays the part a CDN plays in production: it forwards every request to khazina and reports the payer as `8.8.8.8` in `X-Forwarded-For`. Khazina trusts that proxy through `TRUSTED_PROXIES`, exactly as it trusts a real CDN, so the production code reads the client IP unchanged. The setup spec checks that khazina really sees `8.8.8.8`.

The tunnel address is public, so the edge also locks it. Each run makes a random key, and the edge answers `404` to any request that doesn't carry it, so someone who learns the address mid-run reaches nothing. The test browser adds the key only on requests to the tunnel, and the Node helpers add it to their calls. The key dies with the run.

Tests run one at a time (`workers: 1`). loca.lt gives a tunnel only two connections, so parallel browsers would make bursts of requests the tunnel drops. Khazina's `CHECKOUT_URL` is the tunnel's address, so every checkout URL it builds goes through it. The 3-D Secure return URL does not need to be public, since the bank only tells the browser where to go back to.

Put your MPGS test merchant credentials in `mise.local.toml` at the repo root
(`mise run setup` creates it), then from the repo root:

```bash
mise run test:e2e
```
