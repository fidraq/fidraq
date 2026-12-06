import { createFileRoute } from "@tanstack/react-router"
import { useSuspenseQuery } from "@tanstack/react-query"
import { listPaymentLinks } from "@/gen/fidraq/payments/v1/payment_links-PaymentLinkService_connectquery"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"

const linksQuery = (accountId: string, mode: Mode) => queryOf(listPaymentLinks, { accountId, environment: paymentsEnvironment(mode), pageSize: 50 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/links/")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(linksQuery(params.accountId, context.mode)),
  component: Links,
})

function Links() {
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data } = useSuspenseQuery(linksQuery(accountId, mode))
  return (
    <>
      <PageHeader title={m.nav_links()} />
      {data.paymentLinks.length === 0 ? (
        <EmptyState title={m.links_empty_title()} body={m.links_empty_body()} />
      ) : (
        <ul className="divide-y text-sm">
          {data.paymentLinks.map((link) => (
            <li key={link.id} className="flex justify-between gap-4 py-2">
              <span>{link.description}</span>
              <span className="tabular-nums">{formatMoney(link.amount, link.currencyCode)}</span>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
