# diwan

Fidraq's dashboard: React 19, TanStack Router and Query, Connect clients generated from `proto/` into the shared `@fidraq/proto` package (`packages/proto`), and Paraglide for Arabic and English.

Run everything through mise from the repository root:

- `mise run dev`: the dashboard with the API
- `mise run gen`: regenerate `packages/proto` and `src/paraglide`
- `mise run lint:diwan`: oxlint (type-aware, on TypeScript 7 through tsgolint) and `tsc -b`

Lint rules live in `.oxlintrc.json`. `src/components/ui` is shadcn's code and is not linted.
