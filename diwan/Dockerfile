FROM oven/bun:1.4.5-alpine AS base
WORKDIR /app
COPY package.json bun.lock bunfig.toml ./
COPY diwan/package.json diwan/
COPY docs/site/package.json docs/site/
COPY khazina/tests/e2e/package.json khazina/tests/e2e/
COPY packages/brand/package.json packages/brand/
COPY packages/devkit/package.json packages/devkit/
COPY packages/proto/package.json packages/proto/
RUN bun install --frozen-lockfile --filter diwan
COPY packages/brand packages/brand
COPY packages/proto packages/proto
COPY docs/agent-prompt.md docs/
COPY diwan diwan
WORKDIR /app/diwan

FROM base AS dev
EXPOSE 5173
CMD ["bun", "run", "dev", "--host"]

FROM base AS builder
RUN bun run build

FROM caddy:2.11.9-alpine AS prod
COPY --from=builder /app/diwan/dist /srv
COPY diwan/Caddyfile /etc/caddy/Caddyfile
ENV XDG_CONFIG_HOME=/tmp/caddy XDG_DATA_HOME=/tmp/caddy
USER 65532:65532
EXPOSE 8080
