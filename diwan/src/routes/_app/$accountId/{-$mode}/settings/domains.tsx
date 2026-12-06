import { createFileRoute } from "@tanstack/react-router"
import { useSuspenseQuery } from "@tanstack/react-query"
import { listPaymentMethodDomains } from "@/gen/fidraq/payments/v1/payment_method_domains-PaymentMethodDomainService_connectquery"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { m } from "@/paraglide/messages"

const domainsQuery = (accountId: string, mode: Mode) => queryOf(listPaymentMethodDomains, { accountId, environment: paymentsEnvironment(mode), pageSize: 50 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/settings/domains")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(domainsQuery(params.accountId, context.mode)),
  component: Domains,
})

function Domains() {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data } = useSuspenseQuery(domainsQuery(accountId, mode))
  return (
    <>
      <PageHeader title={m.nav_domains()} />
      {data.paymentMethodDomains.length === 0 ? (
        <EmptyState title={m.domains_empty_title()} body={m.domains_empty_body()} />
      ) : (
        <ul className="divide-y text-sm">
          {data.paymentMethodDomains.map((domain) => (
            <li key={domain.id} className="py-2">
              {domain.domainName}
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
