import type { ComponentType } from "react"
import { createFileRoute, Link } from "@tanstack/react-router"
import { Bank, CaretRight, Globe, type IconProps } from "@phosphor-icons/react"
import { PageHeader } from "@/components/app/states"
import { DefaultCurrency } from "@/components/app/DefaultCurrency"
import { paymentSettingsQuery } from "@/hooks/use-currencies"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/_app/$accountId/{-$mode}/settings/")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(paymentSettingsQuery(params.accountId, context.mode)),
  component: Settings,
})

type Destination = "/$accountId/{-$mode}/settings/gateways" | "/$accountId/{-$mode}/settings/domains"

function Settings() {
  const { accountId, mode: segment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const pages: { to: Destination; icon: ComponentType<IconProps>; title: string; body: string }[] = [
    { to: "/$accountId/{-$mode}/settings/gateways", icon: Bank, title: m.nav_gateways(), body: m.settings_gateways_body() },
    { to: "/$accountId/{-$mode}/settings/domains", icon: Globe, title: m.nav_domains(), body: m.settings_domains_body() },
  ]
  return (
    <>
      <PageHeader title={m.nav_settings()}>
        <p className="max-w-2xl text-sm text-muted-foreground">{mode === "test" ? m.settings_intro_test() : m.settings_intro_live()}</p>
      </PageHeader>
      <div className="flex max-w-4xl flex-col gap-10">
        <section aria-labelledby="settings-payments">
          <h2 id="settings-payments" className="text-section">
            {m.settings_payments()}
          </h2>
          <div className="mt-2 border-y border-border-subtle">
            <DefaultCurrency accountId={accountId} mode={mode} segment={segment} />
          </div>
        </section>
        <section aria-labelledby="settings-connections">
          <h2 id="settings-connections" className="text-section">
            {m.settings_connections()}
          </h2>
          <ul className="mt-3 grid gap-3 sm:grid-cols-2">
            {pages.map(({ to, icon: Icon, title, body }) => (
              <li key={to}>
                <Link to={to} params={{ accountId, mode: segment }} className="group flex h-full items-start gap-3 rounded-lg border p-4 transition-colors hover:bg-muted/50 focus-visible:outline-2 focus-visible:outline-ring">
                  <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted">
                    <Icon className="size-4.5" />
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="text-sm font-medium group-hover:text-primary">{title}</span>
                    <span className="text-sm text-muted-foreground">{body}</span>
                  </span>
                  <CaretRight className="mt-1 size-4 shrink-0 text-muted-foreground rtl:rotate-180" />
                </Link>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </>
  )
}
