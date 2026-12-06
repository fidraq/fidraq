import { createFileRoute } from "@tanstack/react-router"
import { useSuspenseQuery } from "@tanstack/react-query"
import { listGateways } from "@/gen/fidraq/dashboard/gateway/v1/gateway-GatewayService_connectquery"
import { queryOf } from "@/core/api/queries"
import { gatewayEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { m } from "@/paraglide/messages"

const gatewaysQuery = (accountId: string, mode: Mode) => queryOf(listGateways, { accountId, environment: gatewayEnvironment(mode), pageSize: 50 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/settings/gateways")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(gatewaysQuery(params.accountId, context.mode)),
  component: Gateways,
})

function Gateways() {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data } = useSuspenseQuery(gatewaysQuery(accountId, mode))
  return (
    <>
      <PageHeader title={m.nav_gateways()} />
      {data.gateways.length === 0 ? (
        <EmptyState title={m.gateways_empty_title()} body={m.gateways_empty_body()} />
      ) : (
        <ul className="divide-y text-sm">
          {data.gateways.map((gateway) => (
            <li key={gateway.id} className="flex justify-between gap-4 py-2">
              <span>{gateway.displayName}</span>
              <span className="text-muted-foreground">{gateway.active ? m.gateway_active() : m.gateway_inactive()}</span>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
