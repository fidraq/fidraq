import { useState } from "react"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"
import { Code } from "@connectrpc/connect"
import { listPaymentIntents } from "@fidraq/proto/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { PaymentIntent_State } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { EmptyState, PageHeader } from "@/components/app/states"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Skeletonize } from "@/components/app/Skeletonize"
import { placeholderIntents } from "@/core/placeholders"
import { problemOf } from "@/core/errors"
import { PaymentsTable } from "@/components/app/PaymentsTable"
import { Button } from "@/components/ui/button"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { oneOf } from "@/lib/oneOf"
import { Plus, WarningCircle } from "@phosphor-icons/react"
import { CreatePaymentDialog } from "@/components/app/CreatePaymentDialog"
import { PaymentFilters, type PaymentFilterValues } from "@/components/app/PaymentFilters"
import { useCurrencies } from "@/hooks/use-currencies"
import { looksLikeEmail } from "@/lib/email"
import { amountProblem } from "@/lib/money"
import { m } from "@/paraglide/messages"

const statuses = ["all", "succeeded", "incomplete", "canceled"] as const
type Status = (typeof statuses)[number]

const statesOf: Record<Status, PaymentIntent_State[]> = {
  all: [],
  succeeded: [PaymentIntent_State.SUCCEEDED],
  incomplete: [PaymentIntent_State.REQUIRES_PAYMENT_METHOD, PaymentIntent_State.REQUIRES_ACTION, PaymentIntent_State.PROCESSING],
  canceled: [PaymentIntent_State.CANCELED],
}

const labels: Record<Status, () => string> = {
  all: m.payments_tab_all,
  succeeded: m.payments_tab_succeeded,
  incomplete: m.payments_tab_incomplete,
  canceled: m.payments_tab_canceled,
}

const pageSize = 25

type Search = PaymentFilterValues & { status?: Exclude<Status, "all">; pages?: string[] }

const currencyShape = /^[A-Z]{3}$/

const intentsQuery = (accountId: string, mode: Mode, search: Search) =>
  queryOf(listPaymentIntents, {
    accountId,
    environment: paymentsEnvironment(mode),
    states: statesOf[search.status ?? "all"],
    customerEmail: search.email ?? "",
    amount: search.amount ?? "",
    currencyCode: search.amount ? (search.currency ?? "") : "",
    needsAttention: search.attention === true,
    pageSize,
    pageToken: search.pages?.at(-1) ?? "",
  })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/payments/")({
  validateSearch: (search: Record<string, unknown>): Search => {
    const status = typeof search.status === "string" ? oneOf(statuses, search.status) : undefined
    const pages = Array.isArray(search.pages) ? search.pages.filter((p): p is string => typeof p === "string") : []
    const email = typeof search.email === "string" && looksLikeEmail(search.email) ? search.email.trim() : undefined
    const currency = typeof search.currency === "string" && currencyShape.test(search.currency) ? search.currency : undefined
    const amount = typeof search.amount === "string" && currency && !amountProblem(search.amount, currency) ? search.amount.trim() : undefined
    return {
      status: status === "all" ? undefined : status,
      pages: pages.length > 0 ? pages : undefined,
      email,
      amount,
      currency: amount ? currency : undefined,
      attention: search.attention === true || search.attention === "true" ? true : undefined,
    }
  },
  loaderDeps: ({ search }) => search,
  loader: ({ context, params, deps }) => {
    void context.queryClient.prefetchQuery(intentsQuery(params.accountId, context.mode, deps))
  },
  component: Payments,
})

function Payments() {
  const [paying, setPaying] = useState(false)
  const { accountId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const search = Route.useSearch()
  const navigate = useNavigate({ from: Route.fullPath })
  const query = useQuery(intentsQuery(accountId, mode, search))
  const status = search.status ?? "all"
  const pages = search.pages ?? []
  const { currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const filtered = status !== "all" || search.email !== undefined || search.amount !== undefined || search.attention !== undefined
  const refused = query.error && problemOf(query.error).code === Code.InvalidArgument ? problemOf(query.error) : undefined
  if (query.error && !refused) throw query.error
  const loading = query.isPending && !refused
  const intents = query.data?.paymentIntents ?? placeholderIntents(pageSize)
  const next = query.data?.nextPageToken ?? ""

  return (
    <>
      <PageHeader
        title={m.nav_payments()}
        actions={
          <Button onClick={() => setPaying(true)}>
            <Plus weight="bold" />
            {m.payment_new_title()}
          </Button>
        }
      >
        <Tabs
          value={status}
          onValueChange={(v) => {
            const picked = oneOf(statuses, v)
            if (picked) void navigate({ search: (s: Search) => ({ ...s, status: picked === "all" ? undefined : picked, pages: undefined }) })
          }}
        >
          <TabsList variant="line" className="w-full justify-start overflow-x-auto border-b border-border">
            {statuses.map((s) => (
              <TabsTrigger key={s} value={s} className="flex-none">
                {labels[s]()}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
        <PaymentFilters values={search} currencies={currencies} defaultCurrency={defaultCurrency} onChange={(values) => void navigate({ search: { status: search.status, ...values } })} />
      </PageHeader>
      {refused ? (
        <Alert variant="destructive">
          <WarningCircle />
          <AlertTitle>{m.payments_filter_refused()}</AlertTitle>
          <AlertDescription>{refused.message}</AlertDescription>
        </Alert>
      ) : !loading && intents.length === 0 ? (
        <EmptyState title={filtered ? m.payments_empty_filtered_title() : m.payments_empty_title()} body={filtered ? m.payments_empty_filtered_body() : m.payments_empty_body()} />
      ) : (
        <Skeletonize loading={loading}>
          <PaymentsTable intents={intents} />
        </Skeletonize>
      )}
      {!refused && (pages.length > 0 || next !== "") && (
        <div className="flex justify-end gap-2 pt-4">
          <Button variant="outline" disabled={pages.length === 0} onClick={() => void navigate({ search: (s: Search) => ({ ...s, pages: pages.length > 1 ? pages.slice(0, -1) : undefined }) })}>
            {m.common_previous()}
          </Button>
          <Button variant="outline" disabled={next === ""} onClick={() => void navigate({ search: (s: Search) => ({ ...s, pages: [...pages, next] }) })}>
            {m.common_next()}
          </Button>
        </div>
      )}
      <CreatePaymentDialog open={paying} onOpenChange={setPaying} />
    </>
  )
}
