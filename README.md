# Fidraq | فِضْرَق

Open-source card payments through your own bank's gateway. Your bank gives you a Mastercard Gateway (MPGS) account; Fidraq turns it into a hosted checkout with 3-D Secure, payment links, a merchant dashboard and an API. The money goes from your customer straight to your bank account and never passes through Fidraq. Card numbers go from the customer's browser straight into the gateway's own fields, so they never touch Fidraq either.

Run it on your own server, one Linux server with k3s or a whole Kubernetes cluster, in Arabic and English.

> **Status: v0.1.** Card payments with 3-D Secure work end to end against MPGS. Refunds and voids are made in your bank's portal for now. Apple Pay comes next.

## What you get

- **Checkout:** a hosted payment page, the same page embedded in your site, or the card fields alone on your own page through `fidraq.js`. Made for phones, in Arabic and English.
- **Payment links:** pay requests to send on WhatsApp or anywhere, with a picture in the link preview.
- **Dashboard:** every payment with its timeline, what the bank said, and the gateway's reference to find it in your bank's portal.
- **API:** REST and Connect from the same handlers, with idempotency keys, test and live keys, and signed webhooks (Standard Webhooks).
- **Safe by design:** a payment is never charged twice, even across timeouts, retries, double clicks and crashes. Read [how](docs/design/payments-core-v1.md).
- **Backups by default:** Barman Cloud to any S3 bucket, with restores to any moment.

Docs, guides and the API reference: [docs.fidraq.com](https://docs.fidraq.com).

## Self-hosting

[Install Fidraq on your server](https://docs.fidraq.com/self-host/kubernetes/): the Helm chart with CloudNativePG, on one server with k3s or on any Kubernetes cluster. Then [backups and restores](https://docs.fidraq.com/self-host/backups/), [monitoring and alerts](https://docs.fidraq.com/self-host/monitoring/), and [upgrades and scaling](https://docs.fidraq.com/self-host/operations/).

Each release publishes the images `ghcr.io/fidraq/fidraq/khazina` and `ghcr.io/fidraq/fidraq/diwan`, and the chart at `oci://ghcr.io/fidraq/charts/fidraq`, all with the same version.

## Repository

| Path | What |
| --- | --- |
| `khazina` | the Go server: payments, the hosted checkout, the APIs |
| `diwan` | the merchant dashboard (React and Vite) |
| `proto` | the API definitions, the source of the server, the clients and the docs |
| `docs` | the design doc, the OpenAPI file and the docs site (Astro Starlight) |
| `website` | fidraq.com |
| `deploy` | The Helm chart |
| `packages/brand` | colours, fonts and wordmarks shared by every surface |

## Development

You need [mise](https://mise.jdx.dev) and a Docker runtime such as [OrbStack](https://orbstack.dev). mise installs every other tool at its pinned version.

```bash
mise install          # Go, Bun, buf, sqlc, templ and the rest
mise run setup        # writes your local secrets into mise.local.toml
mise run dev          # Postgres, khazina and diwan, with hot reload
```

khazina runs on <http://localhost:8080> and diwan on <http://localhost:5173>. `mise.toml` holds the committed defaults and `mise.local.toml` your secrets, never committed; run `mise run setup` again after pulling, and it only adds what you don't have yet.

```bash
mise tasks                 # everything there is
mise run check             # every lint and test that CI runs
mise run test:e2e          # real payments against the MPGS sandbox, with its test merchant in mise.local.toml
mise run test:deploy       # the Helm chart on k3s in a throwaway k3d cluster: install, back up to RustFS, restore
mise run dev:public        # the checkout on a public address, so 3-D Secure and phones work
mise run setup:tunnels     # your own Cloudflare tunnels for the two above, with one sign-in
```

## Contact

Questions: salam@fidraq.com. Security reports: security@fidraq.com, see [SECURITY.md](SECURITY.md).

## License

Copyright (C) 2025-2026 Yazeed AlKhalaf

Fidraq is free software: you can redistribute it and/or modify it under the terms of the GNU Affero General Public License, version 3 only, as published by the Free Software Foundation. See [LICENSE](LICENSE) for the full text.
