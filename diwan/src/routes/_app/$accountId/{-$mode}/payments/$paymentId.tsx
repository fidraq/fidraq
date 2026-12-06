import { createFileRoute, notFound } from "@tanstack/react-router"
import { useSuspenseQuery } from "@tanstack/react-query"
import { getPaymentIntent } from "@/gen/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { queryOf } from "@/core/api/queries"
import { isNotFound } from "@/core/errors"
import { paymentsEnvironment } from "@/core/mode"
import { PageHeader } from "@/components/app/states"
import { IntentState } from "@/components/app/IntentState"
import { formatMoney } from "@/lib/format"

const intentQuery = (paymentIntentId: string) => queryOf(getPaymentIntent, { paymentIntentId })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/payments/$paymentId")({
  loader: async ({ context, params }) => {
    try {
      const intent = await context.queryClient.ensureQueryData(intentQuery(params.paymentId))
      if (intent.accountId !== params.accountId || intent.environment !== paymentsEnvironment(context.mode)) throw notFound()
      return intent
    } catch (err) {
      if (isNotFound(err)) throw notFound()
      throw err
    }
  },
  component: Payment,
})

function Payment() {
  const { paymentId } = Route.useParams()
  const { data: intent } = useSuspenseQuery(intentQuery(paymentId))
  return (
    <>
      <p className="text-sm text-muted-foreground">{intent.id}</p>
      <PageHeader title={formatMoney(intent.amount, intent.currencyCode)} actions={<IntentState state={intent.state} />} />
    </>
  )
}
