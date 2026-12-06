import { createFileRoute, Link } from "@tanstack/react-router"
import { useSuspenseQuery } from "@tanstack/react-query"
import { listPaymentIntents } from "@/gen/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { IntentState } from "@/components/app/IntentState"
import { formatDateTime, formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"

const intentsQuery = (accountId: string, mode: Mode) => queryOf(listPaymentIntents, { accountId, environment: paymentsEnvironment(mode), pageSize: 50 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/payments/")({
  loader: ({ context, params }) => context.queryClient.ensureQueryData(intentsQuery(params.accountId, context.mode)),
  component: Payments,
})

function Payments() {
  const { accountId, mode } = Route.useParams()
  const { mode: current } = Route.useRouteContext()
  const { data } = useSuspenseQuery(intentsQuery(accountId, current))
  return (
    <>
      <PageHeader title={m.nav_payments()} />
      {data.paymentIntents.length === 0 ? (
        <EmptyState title={m.payments_empty_title()} body={m.payments_empty_body()} />
      ) : (
        <table className="w-full text-sm">
          <thead className="text-start text-muted-foreground">
            <tr>
              <th className="py-2 text-start font-medium">{m.payments_amount()}</th>
              <th className="py-2 text-start font-medium">{m.payments_status()}</th>
              <th className="py-2 text-start font-medium">{m.payments_description()}</th>
              <th className="py-2 text-start font-medium">{m.payments_date()}</th>
            </tr>
          </thead>
          <tbody>
            {data.paymentIntents.map((intent) => (
              <tr key={intent.id} className="border-t">
                <td className="py-2">
                  <Link to="/$accountId/{-$mode}/payments/$paymentId" params={{ accountId, mode, paymentId: intent.id }} className="font-medium tabular-nums">
                    {formatMoney(intent.amount, intent.currencyCode)}
                  </Link>
                </td>
                <td className="py-2">
                  <IntentState state={intent.state} />
                </td>
                <td className="py-2 text-muted-foreground">{intent.description}</td>
                <td className="py-2 text-muted-foreground tabular-nums">{formatDateTime(intent.createTime)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  )
}
