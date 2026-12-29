import { useState, type ReactNode } from "react"
import { createFileRoute, Link, notFound } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { CaretRight, CheckCircle, CircleDashed, CreditCard, Prohibit, XCircle } from "@phosphor-icons/react"
import { cancelPaymentIntent, getPaymentIntent, listAttempts } from "@fidraq/proto/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { listGatewayRequests } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_requests-GatewayRequestService_connectquery"
import { PaymentIntentService } from "@fidraq/proto/fidraq/payments/v1/payment_intents_pb"
import { cancelCheckoutSession, listCheckoutSessions } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions-CheckoutSessionService_connectquery"
import { CheckoutSessionService } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions_pb"
import { Attempt_State, CheckoutSession_State, PaymentIntent_State, type Attempt, type CheckoutSession, type Environment, type PaymentIntent } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { GatewayRequestService, type GatewayRequest } from "@fidraq/proto/fidraq/dashboard/gateway/v1/gateway_requests_pb"
import type { Timestamp } from "@bufbuild/protobuf/wkt"
import { timestampMs } from "@bufbuild/protobuf/wkt"
import { queryOf } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { Skeletonize } from "@/components/app/Skeletonize"
import { CopyButton } from "@/components/app/CopyButton"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderAttempts, placeholderIntent, placeholderRequests, placeholderSessions } from "@/core/placeholders"
import { paymentsEnvironment } from "@/core/mode"
import { PageHeader } from "@/components/app/states"
import { IntentState } from "@/components/app/IntentState"
import { AttemptState } from "@/components/app/AttemptState"
import { authenticationLabel, brandName, cardOf, failureLabel } from "@/lib/payments"
import { Button } from "@/components/ui/button"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime, formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { CardBrand } from "@/components/app/CardBrand"
import { isolate } from "@/lib/bidi"

const intentQuery = (paymentIntentId: string) => queryOf(getPaymentIntent, { paymentIntentId })
const attemptsQuery = (paymentIntentId: string) => queryOf(listAttempts, { paymentIntentId, pageSize: 100 })
const requestsQuery = (paymentIntentId: string) => queryOf(listGatewayRequests, { paymentIntentId, pageSize: 100 })
const sessionQuery = (accountId: string, environment: Environment, paymentIntentId: string) => queryOf(listCheckoutSessions, { accountId, environment, paymentIntentId, pageSize: 1 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/payments/$paymentId")({
  loader: ({ context, params }) => {
    void context.queryClient.prefetchQuery(intentQuery(params.paymentId))
    void context.queryClient.prefetchQuery(attemptsQuery(params.paymentId))
    void context.queryClient.prefetchQuery(requestsQuery(params.paymentId))
    void context.queryClient.prefetchQuery(sessionQuery(params.accountId, paymentsEnvironment(context.mode), params.paymentId))
  },
  component: Payment,
})

const cancelable = new Set([PaymentIntent_State.REQUIRES_PAYMENT_METHOD, PaymentIntent_State.REQUIRES_ACTION])

function Payment() {
  useTimeZone()
  const { paymentId } = Route.useParams()
  const { accountId, mode: modeSegment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const intentLoad = useLoaded(intentQuery(paymentId), placeholderIntent)
  const attemptsLoad = useLoaded(attemptsQuery(paymentId), placeholderAttempts)
  const requestsLoad = useLoaded(requestsQuery(paymentId), placeholderRequests)
  const sessionsLoad = useLoaded(sessionQuery(accountId, paymentsEnvironment(mode), paymentId), placeholderSessions)
  const intent = intentLoad.data
  const attempts = attemptsLoad.data
  const requests = requestsLoad.data
  const sessions = sessionsLoad.data
  const loading = intentLoad.loading || attemptsLoad.loading || requestsLoad.loading || sessionsLoad.loading
  if (!intentLoad.loading && (intent.accountId !== accountId || intent.environment !== paymentsEnvironment(mode))) throw notFound()
  const session = sessions.checkoutSessions.at(0)
  const canCancel = cancelable.has(intent.state) && (!session || session.state === CheckoutSession_State.OPEN)
  const latest = attempts.attempts.at(0)
  const card = cardOf(latest)
  const bankReference = attempts.attempts.find((a) => a.state === Attempt_State.SUCCEEDED)?.gatewayReference

  return (
    <Skeletonize loading={loading}>
    <div className="flex flex-col gap-10">
      <div>
        <p className="flex items-center gap-1.5 pt-2 text-sm text-muted-foreground">
          <CreditCard className="size-4" />
          {m.payment_label()}
          <span className="font-mono text-xs" dir="ltr">
            {intent.id}
          </span>
        </p>
        <PageHeader
          title={
            <span className="flex items-center gap-3">
              <span className="tabular-nums">{formatMoney(intent.amount, intent.currencyCode)}</span>
              <IntentState state={intent.state} />
            </span>
          }
          actions={canCancel ? <CancelPayment intent={intent} session={session} /> : undefined}
        />
        <dl className="grid grid-cols-2 gap-x-6 gap-y-4 border-y py-4 md:flex md:divide-x md:py-3 rtl:md:divide-x-reverse">
          <Summary label={m.payment_last_update()}>{formatDateTime(intent.updateTime)}</Summary>
          <Summary label={m.payments_customer()}>{intent.customerDetails?.email || intent.customerDetails?.name || "—"}</Summary>
          <Summary label={m.payment_method()}>{card ? <CardLabel brand={card.brand} last4={card.last4} /> : "—"}</Summary>
        </dl>
      </div>

      <Section title={m.payment_timeline()}>
        <Timeline intent={intent} attempts={attempts.attempts} />
      </Section>

      <Section title={m.payment_details()}>
        <Details>
          <Row label={m.payments_amount()}>{formatMoney(intent.amount, intent.currencyCode)}</Row>
          <Row label={m.payments_status()}>
            <IntentState state={intent.state} />
          </Row>
          <Row label={m.payments_description()}>{intent.description || "—"}</Row>
          <Row label={m.payment_reference()}>{intent.externalId ? <span dir="ltr">{intent.externalId}</span> : "—"}</Row>
          {session && (
            <Row label={m.payment_checkout()}>
              <span className="font-mono text-xs" dir="ltr">
                {session.id}
              </span>
            </Row>
          )}
          {session?.paymentLinkId && (
            <Row label={m.link_label()}>
              <Link to="/$accountId/{-$mode}/links/$linkId" params={{ accountId, mode: modeSegment, linkId: session.paymentLinkId }} className="font-mono text-xs text-primary hover:underline" dir="ltr">
                {session.paymentLinkId}
              </Link>
            </Row>
          )}
          {bankReference && (
            <Row label={m.payment_bank_reference()}>
              <span className="flex items-center gap-1">
                <span className="min-w-0 truncate font-mono text-xs" dir="ltr">
                  {bankReference}
                </span>
                <CopyButton value={bankReference} label={m.payment_bank_reference_copy()} variant="ghost" size="icon-xs" />
              </span>
              {intent.state === PaymentIntent_State.SUCCEEDED && <p className="mt-1 text-xs text-muted-foreground">{m.payment_refund_in_bank()}</p>}
            </Row>
          )}
          <Row label={m.payment_created()}>{formatDateTime(intent.createTime)}</Row>
          {intent.succeedTime && <Row label={m.payment_succeeded_at()}>{formatDateTime(intent.succeedTime)}</Row>}
          {intent.cancelTime && <Row label={m.payment_canceled_at()}>{formatDateTime(intent.cancelTime)}</Row>}
        </Details>
      </Section>

      <Section title={m.payments_customer()}>
        <Details>
          <Row label={m.customer_name()}>{intent.customerDetails?.name || "—"}</Row>
          <Row label={m.customer_email()}>{intent.customerDetails?.email ? <span dir="ltr">{intent.customerDetails.email}</span> : "—"}</Row>
          <Row label={m.customer_phone()}>{intent.customerDetails?.phone ? <span dir="ltr">{intent.customerDetails.phone}</span> : "—"}</Row>
        </Details>
      </Section>

      {Object.keys(intent.metadata).length > 0 && (
        <Section title={m.payment_metadata()}>
          <Details>
            {Object.entries(intent.metadata)
              .toSorted(([a], [b]) => a.localeCompare(b))
              .map(([key, value]) => (
                <Row key={key} label={key}>
                  <span dir="auto">{value || "—"}</span>
                </Row>
              ))}
          </Details>
        </Section>
      )}

      <Section title={m.payment_attempts()}>
        {attempts.attempts.length === 0 ? <p className="text-sm text-muted-foreground">{m.payment_no_attempts()}</p> : <Attempts attempts={attempts.attempts} />}
      </Section>

      <Section title={m.payment_requests()} hint={m.payment_requests_hint()}>
        {requests.gatewayRequests.length === 0 ? <p className="text-sm text-muted-foreground">{m.payment_no_requests()}</p> : <Requests requests={requests.gatewayRequests} />}
      </Section>
    </div>
    </Skeletonize>
  )
}

function Summary({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 md:px-6 md:first:ps-0">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="truncate text-sm">{children}</dd>
    </div>
  )
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      <div className="flex flex-col gap-1 border-b pb-3">
        <h2 className="text-section">{title}</h2>
        {hint && <p className="text-sm text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </section>
  )
}

function Details({ children }: { children: ReactNode }) {
  return <dl className="grid max-w-2xl gap-3 text-sm">{children}</dl>
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[10rem_1fr] items-center gap-4 max-sm:grid-cols-1 max-sm:gap-0.5">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}

function CardLabel({ brand, last4 }: { brand: string; last4: string }) {
  return (
    <span dir="ltr" className="inline-flex items-center gap-2 tabular-nums">
      <CardBrand brand={brand} />
      <span className="sr-only">{brandName(brand)}</span>
      <span>•••• {last4}</span>
    </span>
  )
}

type Event = { at: Timestamp; icon: ReactNode; title: string; detail?: string }

function Timeline({ intent, attempts }: { intent: PaymentIntent; attempts: Attempt[] }) {
  const events: Event[] = []
  if (intent.createTime) events.push({ at: intent.createTime, icon: <CircleDashed className="size-4 text-muted-foreground" />, title: m.timeline_created() })
  for (const attempt of attempts) {
    if (attempt.state === Attempt_State.FAILED && attempt.updateTime) {
      events.push({ at: attempt.updateTime, icon: <XCircle weight="fill" className="size-4 text-danger" />, title: m.timeline_failed(), detail: failureLabel(attempt.failureCode) })
    }
  }
  if (intent.succeedTime) events.push({ at: intent.succeedTime, icon: <CheckCircle weight="fill" className="size-4 text-success" />, title: m.timeline_succeeded() })
  if (intent.cancelTime) events.push({ at: intent.cancelTime, icon: <Prohibit className="size-4 text-muted-foreground" />, title: m.timeline_canceled() })
  events.sort((a, b) => timestampMs(b.at) - timestampMs(a.at))
  return (
    <ol className="flex flex-col">
      {events.map((event, i) => (
        <li key={`${timestampMs(event.at)}-${i}`} className="relative flex gap-3 pb-5 last:pb-0">
          {i < events.length - 1 && <span aria-hidden className="absolute start-2 top-5 bottom-0 w-px -translate-x-1/2 bg-border rtl:translate-x-1/2" />}
          <span className="relative mt-0.5 flex size-4 shrink-0 items-center justify-center bg-background">{event.icon}</span>
          <div className="flex flex-col gap-0.5 text-sm">
            <span className="font-medium">{event.title}</span>
            {event.detail && <span className="text-muted-foreground">{event.detail}</span>}
            <span className="text-xs text-muted-foreground">{formatDateTime(event.at)}</span>
          </div>
        </li>
      ))}
    </ol>
  )
}

function Attempts({ attempts }: { attempts: Attempt[] }) {
  return (
    <>
      <ul className="divide-y border-y md:hidden">
        {attempts.map((attempt) => {
          const card = cardOf(attempt)
          return (
            <li key={attempt.id} className="flex flex-col gap-1 py-3 text-sm">
              <span className="flex items-center justify-between gap-3">
                {card ? <CardLabel brand={card.brand} last4={card.last4} /> : "—"}
                <AttemptState state={attempt.state} />
              </span>
              {attempt.failureCode && <span className="text-muted-foreground">{failureLabel(attempt.failureCode)}</span>}
              <span className="flex justify-between gap-3 text-xs text-muted-foreground">
                <span>
                  {m.attempt_authentication()}: {attempt.authentication ? authenticationLabel(attempt.authentication.result) : "—"}
                </span>
                <span className="tabular-nums">{formatDateTime(attempt.createTime)}</span>
              </span>
            </li>
          )
        })}
      </ul>
      <Table className="max-md:hidden">
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>{m.payment_method()}</TableHead>
            <TableHead>{m.payments_status()}</TableHead>
            <TableHead>{m.attempt_authentication()}</TableHead>
            <TableHead>{m.attempt_reason()}</TableHead>
            <TableHead className="text-end">{m.payments_date()}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {attempts.map((attempt) => {
            const card = cardOf(attempt)
            return (
              <TableRow key={attempt.id} className="hover:bg-transparent">
                <TableCell>{card ? <CardLabel brand={card.brand} last4={card.last4} /> : "—"}</TableCell>
                <TableCell>
                  <AttemptState state={attempt.state} />
                </TableCell>
                <TableCell className="text-muted-foreground">{attempt.authentication ? authenticationLabel(attempt.authentication.result) : "—"}</TableCell>
                <TableCell className="text-muted-foreground">
                  {attempt.failureCode ? failureLabel(attempt.failureCode) : "—"}
                  {attempt.gatewayFailureCode && (
                    <span className="ms-2 font-mono text-xs" dir="ltr">
                      {attempt.gatewayFailureCode}
                    </span>
                  )}
                </TableCell>
                <TableCell className="text-end text-muted-foreground tabular-nums">{formatDateTime(attempt.createTime)}</TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </>
  )
}

function Requests({ requests }: { requests: GatewayRequest[] }) {
  return (
    <ul className="divide-y rounded-lg border">
      {requests.map((request) => (
        <RequestRow key={request.id} request={request} />
      ))}
    </ul>
  )
}

function pathOf(url: string) {
  try {
    return new URL(url).pathname
  } catch {
    return url
  }
}

function RequestRow({ request }: { request: GatewayRequest }) {
  const [open, setOpen] = useState(false)
  const ok = request.httpStatus >= 200 && request.httpStatus < 300
  const duration = request.startTime && request.finishTime ? timestampMs(request.finishTime) - timestampMs(request.startTime) : undefined
  return (
    <li>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full items-center gap-3 px-3 py-2.5 text-start text-sm hover:bg-muted/60">
        <CaretRight className={`size-3.5 shrink-0 text-muted-foreground transition-transform rtl:-scale-x-100 ${open ? "rotate-90 rtl:-rotate-90" : ""}`} />
        <span className={`w-10 shrink-0 font-mono text-xs font-semibold ${ok ? "text-success" : "text-danger"}`} dir="ltr">
          {request.httpStatus || "—"}
        </span>
        <span className="min-w-0 flex-1 truncate font-mono text-xs" dir="ltr">
          {request.httpMethod} {pathOf(request.url)}
        </span>
        {duration !== undefined && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{m.request_duration({ ms: duration })}</span>}
        <span className="shrink-0 text-xs text-muted-foreground tabular-nums max-sm:hidden">{formatDateTime(request.startTime)}</span>
      </button>
      {open && (
        <div className="grid gap-3 border-t bg-muted/40 p-3 lg:grid-cols-2" dir="ltr">
          {request.error && <Code label={m.request_error()} body={request.error} />}
          <Code label={m.request_sent()} body={request.requestBody} />
          <Code label={m.request_received()} body={request.responseBody} />
        </div>
      )}
    </li>
  )
}

function pretty(body: string) {
  try {
    return JSON.stringify(JSON.parse(body), null, 2)
  } catch {
    return body
  }
}

function Code({ label, body }: { label: string; body: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <pre className="max-h-80 overflow-auto rounded-md border bg-background p-3 font-mono text-xs leading-5">{body ? pretty(body) : "—"}</pre>
    </div>
  )
}

function CancelPayment({ intent, session }: { intent: PaymentIntent; session: CheckoutSession | undefined }) {
  const queryClient = useQueryClient()
  const cancelIntent = useMutation(cancelPaymentIntent)
  const cancelSession = useMutation(cancelCheckoutSession)
  const cancel = session ? cancelSession : cancelIntent
  const run = async () => {
    try {
      if (session) await cancelSession.mutateAsync({ checkoutSessionId: session.id })
      else await cancelIntent.mutateAsync({ paymentIntentId: intent.id })
    } catch {
      return
    }
    await Promise.all([PaymentIntentService, CheckoutSessionService, GatewayRequestService].map((schema) => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema, cardinality: undefined }) })))
    setOpen(false)
  }
  const [open, setOpen] = useState(false)
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) cancel.reset()
        setOpen(next)
      }}
    >
      <AlertDialogTrigger asChild>
        <Button variant="outline">{m.payment_cancel()}</Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{m.payment_cancel_title()}</AlertDialogTitle>
          <AlertDialogDescription>{m.payment_cancel_body({ amount: isolate(formatMoney(intent.amount, intent.currencyCode)) })}</AlertDialogDescription>
        </AlertDialogHeader>
        {cancel.isError && <p role="alert" className="text-sm text-destructive">{problemOf(cancel.error).message}</p>}
        <AlertDialogFooter>
          <AlertDialogCancel>{m.payment_cancel_keep()}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={cancel.isPending}
            onClick={(e) => {
              e.preventDefault()
              void run()
            }}
          >
            {m.payment_cancel_confirm()}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
