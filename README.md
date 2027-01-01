# Fidraq | فِضْرَق

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="packages/brand/diagrams/github/hero-dark.png">
  <img alt="The Fidraq payment page on an iPhone in English and in Arabic, in front of the merchant dashboard showing a test payment that succeeded" src="packages/brand/diagrams/github/hero-light.png">
</picture>

Open-source card payments through your own bank's gateway: a hosted checkout with 3-D Secure, payment links, a merchant dashboard and an API, on the Mastercard Gateway (MPGS) account your bank gives you.

[Docs](https://docs.fidraq.com) · [Quickstart](https://docs.fidraq.com/quickstart/) · [Self-host](https://docs.fidraq.com/self-host/kubernetes/) · [API reference](https://docs.fidraq.com/api/)

[![License: AGPL-3.0](https://img.shields.io/github/license/fidraq/fidraq)](LICENSE) [![Latest release](https://img.shields.io/github/v/release/fidraq/fidraq?include_prereleases&sort=semver)](https://github.com/fidraq/fidraq/releases) [![Check](https://github.com/fidraq/fidraq/actions/workflows/check.yaml/badge.svg?branch=main)](https://github.com/fidraq/fidraq/actions/workflows/check.yaml)

> **Status: v0.1.** Card payments with 3-D Secure work end to end against MPGS. Refunds and voids are made in your bank's portal for now. Apple Pay comes next.

## What you get

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="website/src/recording/test-payment-dark.gif">
  <img align="right" width="240" alt="A real test payment on a phone against the MPGS test system, sped up, with the waits cut out: the customer types an email, a test card and a name, pays, passes the bank's 3-D Secure check, and sees the payment complete" src="website/src/recording/test-payment-light.gif">
</picture>

- **Checkout:** a hosted payment page, the same page embedded in your site, or the card fields alone on your own page through `fidraq.js`. Made for phones, in Arabic and English.
- **Payment links** to send on WhatsApp or anywhere, with a picture in the link preview.
- **Dashboard:** every payment with its timeline, what the bank said, and the gateway's reference to find it in your bank's portal.
- **API:** REST, with idempotency keys, test and live keys, and signed webhooks (Standard Webhooks).
- **Safe by design:** a payment is never charged twice, even across timeouts, retries, double clicks and crashes. Read [how](docs/design/payments-core-v1.md).
- **Nothing passes through Fidraq:** the money goes from your customer straight to your bank account, and card numbers go from the browser straight into the gateway's own fields.
- **Backups by default:** Barman Cloud to any S3 bucket, with restores to any moment.

<br clear="right">

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="packages/brand/diagrams/github/how-fidraq-fits-dark.svg">
  <img alt="How Fidraq fits between your site and your bank, and what is inside it" src="packages/brand/diagrams/github/how-fidraq-fits-light.svg">
</picture>

More in [how Fidraq works](https://docs.fidraq.com/how-fidraq-works/).

## Quickstart

Create a checkout session with a test key, then send the customer to the `url` in the answer:

```bash
curl -X POST https://api.fidraq.com/v1/checkoutSessions \
  -u "$FIDRAQ_SECRET_KEY:" \
  -H "Idempotency-Key: $(uuidgen)" \
  -H "Content-Type: application/json" \
  -d '{"amount": "15.000", "currencyCode": "BHD", "description": "Order 1001"}'
```

The [quickstart](https://docs.fidraq.com/quickstart/) goes on with test cards and reading the result.

## Self-host

One Linux server with k3s is enough; the same Helm chart runs on any Kubernetes cluster.

```bash
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION='v1.37.4+k3s1' sh -s - server
curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4 | bash -s -- --version v4.3.3
helm install fidraq oci://ghcr.io/fidraq/charts/fidraq --values fidraq.yaml
```

The [install guide](https://docs.fidraq.com/self-host/kubernetes/) has the steps in between: the operators, your secrets and `fidraq.yaml`. Then [backups](https://docs.fidraq.com/self-host/backups/), [monitoring](https://docs.fidraq.com/self-host/monitoring/) and [upgrades](https://docs.fidraq.com/self-host/operations/). Each release publishes the chart and the images `ghcr.io/fidraq/fidraq/khazina` and `ghcr.io/fidraq/fidraq/diwan`, all with the same version.

## Contributing

How the repository is laid out and how to run it locally: [CONTRIBUTING.md](CONTRIBUTING.md).

## Contact

Questions: salam@fidraq.com. Security reports: security@fidraq.com, see [SECURITY.md](SECURITY.md).

## License

Copyright (C) 2025-2027 Yazeed AlKhalaf

Fidraq is free software: you can redistribute it and/or modify it under the terms of the GNU Affero General Public License, version 3 only, as published by the Free Software Foundation. See [LICENSE](LICENSE) for the full text.
