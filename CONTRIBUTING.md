# Contributing to Fidraq

Thanks for helping. This page is how the repository is laid out and how to run it on your machine. For using Fidraq, see the [docs](https://docs.fidraq.com). Report security problems privately, as [SECURITY.md](SECURITY.md) says, never in an issue.

## Repository

| Path | What |
| --- | --- |
| `khazina` | the Go server: payments, the hosted checkout, the APIs |
| `diwan` | the merchant dashboard (React and Vite) |
| `proto` | the API definitions, the source of the server, the clients and the docs |
| `docs` | the design doc, the OpenAPI file and the docs site (Astro Starlight) |
| `website` | fidraq.com |
| `deploy` | the Helm chart |
| `packages/brand` | colours, fonts, wordmarks and diagrams shared by every surface |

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

`mise run record:website` pays real test payments through the MPGS sandbox and saves their screens in `website/src/recording`, along with the test payment GIF in the README. `mise run gen:diagrams` draws the diagrams, and builds the README picture and the social preview from those saved screens.
