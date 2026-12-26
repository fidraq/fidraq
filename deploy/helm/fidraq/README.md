# Fidraq Helm chart

Runs [Fidraq](https://github.com/fidraq/fidraq) payments on Kubernetes: the API with its checkout pages (khazina), the dashboard (diwan), a Postgres database run by CloudNativePG with continuous backups to your own S3 bucket, an Ingress for your three host names, and network policies. Optional: PodMonitors, alert rules and Grafana dashboards.

The full guide, with backups, restores, monitoring and every setting worth knowing, is at [docs.fidraq.com/self-host/kubernetes](https://docs.fidraq.com/self-host/kubernetes/).

## What you need

- Kubernetes 1.32 or newer, such as [k3s](https://k3s.io) on one server.
- Helm 4.
- The [CloudNativePG](https://cloudnative-pg.io) operator, and for backups its [Barman Cloud plugin](https://cloudnative-pg.io/plugin-barman-cloud/), which needs [cert-manager](https://cert-manager.io).
- An ingress controller. The redirect to HTTPS uses a Traefik Middleware, which k3s ships; with another controller, set `ingress.redirectToHTTPS=false`.
- A TLS certificate for the three hosts, from cert-manager or in a Secret you make.
- An S3 bucket at another provider for the backups, and an SMTP provider that sends from your domain.
- For `metrics.*`, the Prometheus Operator CRDs, and a Grafana sidecar for the dashboards. With kube-prometheus-stack, set `metrics.podMonitor.labels.release` and `metrics.prometheusRule.labels.release` to its release name, or it ignores them.

## Install

The chart never makes secrets for you, so make them first, then install:

```sh
kubectl create secret generic fidraq --from-literal=ENCRYPTION_KEY="$(openssl rand -base64 32)" --from-literal=SMTP_PASSWORD='your SMTP password'
kubectl create secret generic fidraq-backups --from-literal=ACCESS_KEY_ID='your key id' --from-literal=ACCESS_SECRET_KEY='your secret key'
helm install fidraq oci://ghcr.io/fidraq/charts/fidraq --set secrets.existingSecret=fidraq --set smtp.from='Fidraq <no-reply@example.com>' \
  --set hosts.dashboard=dashboard.example.com --set hosts.api=api.example.com --set hosts.checkout=checkout.example.com \
  --set backups.destination=s3://fidraq-backups/ --set backups.endpoint=https://s3.eu-central-1.amazonaws.com --set backups.credentialsSecret=fidraq-backups
```

Keep a copy of `ENCRYPTION_KEY`: the gateway credentials in the database can't be read without it.

Every value is described in `values.schema.json`, and Helm refuses a wrong one before it changes anything.
