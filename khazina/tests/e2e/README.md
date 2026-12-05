# e2e tests

Runs a real card payment against the MPGS test gateway. Khazina and Postgres are
started in Docker and exposed through a public https tunnel, because MPGS takes
only an https return URL for 3-D Secure. Khazina's `CHECKOUT_URL` is the tunnel's
address, so every checkout URL it builds is reachable.

Put your MPGS test merchant credentials in `mise.local.toml` at the repo root
(`mise run setup` creates it), then from the repo root:

```bash
mise run test:e2e
```
