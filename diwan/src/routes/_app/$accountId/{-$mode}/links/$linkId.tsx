import { useState, type ReactNode } from "react"
import { createFileRoute, Link, notFound, useNavigate } from "@tanstack/react-router"
import { useQueryClient } from "@tanstack/react-query"
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query"
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt"
import { ArrowSquareOut, LinkSimple } from "@phosphor-icons/react"
import { toast } from "sonner"
import { getPaymentLink, updatePaymentLink } from "@fidraq/proto/fidraq/payments/v1/payment_links-PaymentLinkService_connectquery"
import { PaymentLinkService } from "@fidraq/proto/fidraq/payments/v1/payment_links_pb"
import { listCheckoutSessions } from "@fidraq/proto/fidraq/payments/v1/checkout_sessions-CheckoutSessionService_connectquery"
import type { CheckoutSession, PaymentLink } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { queryOf } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { paymentsEnvironment } from "@/core/mode"
import { PageHeader } from "@/components/app/states"
import { LinkState } from "@/components/app/LinkState"
import { IntentState } from "@/components/app/IntentState"
import { CopyButton } from "@/components/app/CopyButton"
import { Button } from "@/components/ui/button"
import { LocalCalendar } from "@/components/app/LocalCalendar"
import { calendarDate, dayFromCalendar, dayOf, endOfDayIn } from "@/lib/time"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatShortDateTime, formatDateTime, formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"
import { ExpiryNote } from "@/components/app/ExpiryNote"
import { Skeletonize } from "@/components/app/Skeletonize"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderLink, placeholderSessionList } from "@/core/placeholders"

const linkQuery = (paymentLinkId: string) => queryOf(getPaymentLink, { paymentLinkId })
type Search = { pages?: string[] }

const sessionsQuery = (accountId: string, environment: ReturnType<typeof paymentsEnvironment>, paymentLinkId: string, search: Search) =>
  queryOf(listCheckoutSessions, { accountId, environment, paymentLinkId, pageSize: 25, pageToken: search.pages?.at(-1) ?? "" })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/links/$linkId")({
  validateSearch: (search: Record<string, unknown>): Search => {
    const pages = Array.isArray(search.pages) ? search.pages.filter((p): p is string => typeof p === "string") : []
    return { pages: pages.length > 0 ? pages : undefined }
  },
  loaderDeps: ({ search }) => search,
  loader: ({ context, params, deps }) => {
    void context.queryClient.prefetchQuery(linkQuery(params.linkId))
    void context.queryClient.prefetchQuery(sessionsQuery(params.accountId, paymentsEnvironment(context.mode), params.linkId, deps))
  },
  component: PaymentLinkPage,
})

function useRefreshLink() {
  const queryClient = useQueryClient()
  return () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: PaymentLinkService, cardinality: undefined }) })
}

function PaymentLinkPage() {
  useTimeZone()
  const { accountId, linkId } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { data: link, loading } = useLoaded(linkQuery(linkId), placeholderLink)
  if (!loading && (link.accountId !== accountId || link.environment !== paymentsEnvironment(mode))) throw notFound()
  const search = Route.useSearch()
  const pages = search.pages ?? []
  const navigate = useNavigate({ from: Route.fullPath })
  const { data: sessions, loading: sessionsLoading } = useLoaded(sessionsQuery(accountId, paymentsEnvironment(mode), linkId, search), () => placeholderSessionList(3))
  const refresh = useRefreshLink()
  const update = useMutation(updatePaymentLink)
  const [editingExpiry, setEditingExpiry] = useState(false)

  const setActive = (active: boolean) =>
    update.mutate(
      { paymentLinkId: link.id, paymentLink: { active }, updateMask: { paths: ["active"] } },
      {
        onSuccess: async () => {
          toast.success(active ? m.link_turned_on() : m.link_turned_off())
          await refresh()
        },
        onError: (err) => toast.error(problemOf(err).message),
      },
    )

  return (
    <Skeletonize loading={loading}>
    <div className="flex flex-col gap-10">
      <div>
        <p className="flex items-center gap-1.5 pt-2 text-sm text-muted-foreground">
          <LinkSimple className="size-4" />
          {m.link_label()}
          <span className="font-mono text-xs" dir="ltr">
            {link.id}
          </span>
        </p>
        <PageHeader
          title={
            <span className="flex flex-wrap items-center gap-3">
              <span>{link.description}</span>
              <LinkState link={link} />
            </span>
          }
          actions={
            <div className="flex gap-2">
              {link.active ? (
                <Button variant="outline" disabled={update.isPending} onClick={() => setActive(false)}>
                  {m.link_turn_off()}
                </Button>
              ) : (
                <Button variant="outline" disabled={update.isPending} onClick={() => setActive(true)}>
                  {m.link_turn_on()}
                </Button>
              )}
            </div>
          }
        />
        <div className="flex flex-col gap-3 rounded-lg border p-4 sm:flex-row sm:items-center">
          <span className="min-w-0 flex-1 truncate font-mono text-sm" dir="ltr">
            {link.url}
          </span>
          <div className="flex shrink-0 gap-2">
            <CopyButton value={link.url} label={m.link_copy()} variant="outline">
              {m.link_copy()}
            </CopyButton>
            <Button variant="outline" asChild>
              <a href={link.url} target="_blank" rel="noreferrer">
                <ArrowSquareOut />
                {m.link_open()}
              </a>
            </Button>
          </div>
        </div>
      </div>

      <Section title={m.link_details()}>
        <dl className="grid max-w-2xl gap-3 text-sm">
          <Row label={m.link_price()}>{formatMoney(link.amount, link.currencyCode)}</Row>
          <Row label={m.payments_description()}>{link.description}</Row>
          <Row label={m.link_created()}>{formatDateTime(link.createTime)}</Row>
          <Row label={m.link_expires()}>
            <span className="flex flex-wrap items-center gap-3">
              {link.expireTime ? formatDateTime(link.expireTime) : m.link_never()}
              <Button variant="link" className="h-auto p-0" onClick={() => setEditingExpiry(true)}>
                {m.link_change_expiry()}
              </Button>
            </span>
          </Row>
        </dl>
      </Section>

      <Section title={m.nav_payments()}>
        {sessions.checkoutSessions.length === 0 ? (
          <p className="text-sm text-muted-foreground">{m.link_no_payments()}</p>
        ) : (
          <Skeletonize loading={sessionsLoading}>
            <Sessions sessions={sessions.checkoutSessions} />
          </Skeletonize>
        )}
        {!sessionsLoading && (pages.length > 0 || sessions.nextPageToken) && (
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={pages.length === 0} onClick={() => void navigate({ search: { pages: pages.length > 1 ? pages.slice(0, -1) : undefined } })}>
              {m.common_previous()}
            </Button>
            <Button variant="outline" disabled={!sessions.nextPageToken} onClick={() => void navigate({ search: { pages: [...pages, sessions.nextPageToken] } })}>
              {m.common_next()}
            </Button>
          </div>
        )}
      </Section>

      <ExpiryDialog key={link.expireTime ? String(link.expireTime.seconds) : "never"} link={link} open={editingExpiry} onOpenChange={setEditingExpiry} />
    </div>
    </Skeletonize>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4">
      <h2 className="border-b pb-3 text-section">{title}</h2>
      {children}
    </section>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[10rem_1fr] items-center gap-4 max-sm:grid-cols-1 max-sm:gap-0.5">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}

function Sessions({ sessions }: { sessions: CheckoutSession[] }) {
  const [now] = useState(() => new Date())
  const { accountId, mode } = Route.useParams()
  const navigate = useNavigate()
  const paid = sessions.flatMap((session) => (session.paymentIntent ? [{ session, intent: session.paymentIntent }] : []))
  return (
    <>
      <Table className="max-md:hidden">
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>{m.payments_amount()}</TableHead>
            <TableHead>{m.payments_status()}</TableHead>
            <TableHead>{m.payments_customer()}</TableHead>
            <TableHead className="text-end">{m.payments_date()}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {paid.map(({ session, intent }) => {
            return (
              <TableRow key={session.id} className="cursor-pointer" onClick={() => void navigate({ to: "/$accountId/{-$mode}/payments/$paymentId", params: { accountId, mode, paymentId: intent.id } })}>
                <TableCell>
                  <Link to="/$accountId/{-$mode}/payments/$paymentId" params={{ accountId, mode, paymentId: intent.id }} className="font-semibold tabular-nums outline-none focus-visible:underline" onClick={(e) => e.stopPropagation()}>
                    {formatMoney(intent.amount, intent.currencyCode)}
                  </Link>
                </TableCell>
                <TableCell>
                  <IntentState state={intent.state} />
                </TableCell>
                <TableCell className="max-w-56 truncate text-muted-foreground">{intent.customerDetails?.email || session.customerDetails?.email || session.customerDetails?.name}</TableCell>
                <TableCell className="text-end text-muted-foreground tabular-nums">{formatShortDateTime(intent.createTime, now)}</TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
      <ul className="divide-y border-y md:hidden">
        {paid.map(({ session, intent }) => {
          return (
            <li key={session.id}>
              <Link to="/$accountId/{-$mode}/payments/$paymentId" params={{ accountId, mode, paymentId: intent.id }} className="flex items-center justify-between gap-3 py-3">
                <span className="flex flex-col gap-1">
                  <span className="font-semibold tabular-nums">{formatMoney(intent.amount, intent.currencyCode)}</span>
                  <span className="text-sm text-muted-foreground tabular-nums">{formatShortDateTime(intent.createTime, now)}</span>
                </span>
                <IntentState state={intent.state} />
              </Link>
            </li>
          )
        })}
      </ul>
    </>
  )
}

function ExpiryDialog({ link, open, onOpenChange }: { link: PaymentLink; open: boolean; onOpenChange: (open: boolean) => void }) {
  const refresh = useRefreshLink()
  const update = useMutation(updatePaymentLink)
  useTimeZone()
  const [day, setDay] = useState<Date | undefined>(link.expireTime ? calendarDate(dayOf(timestampDate(link.expireTime))) : undefined)
  const [missing, setMissing] = useState(false)
  const [today] = useState(() => calendarDate(dayOf(new Date())))
  const save = (expire: Date | undefined) =>
    update.mutate(
      { paymentLinkId: link.id, paymentLink: { expireTime: expire ? timestampFromDate(endOfDayIn(dayFromCalendar(expire))) : undefined }, updateMask: { paths: ["expire_time"] } },
      {
        onSuccess: async () => {
          toast.success(expire ? m.link_expiry_saved() : m.link_expiry_cleared())
          onOpenChange(false)
          await refresh()
        },
      },
    )
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          update.reset()
          setMissing(false)
          setDay(link.expireTime ? calendarDate(dayOf(timestampDate(link.expireTime))) : undefined)
        }
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-sm">
        <DialogHeader>
          <DialogTitle>{m.link_change_expiry()}</DialogTitle>
          <DialogDescription asChild>
            <div>
              <ExpiryNote day={day} />
            </div>
          </DialogDescription>
        </DialogHeader>
        <LocalCalendar mode="single" selected={day} onSelect={(next) => {
          setDay(next)
          setMissing(false)
        }} disabled={{ before: today }} className="mx-auto rounded-lg border" />
        {missing && (
          <p role="alert" className="text-sm text-destructive">
            {m.link_expiry_pick()}
          </p>
        )}
        {update.isError && (
          <p role="alert" className="text-sm text-destructive">
            {problemOf(update.error).message}
          </p>
        )}
        <DialogFooter>
          {link.expireTime && (
            <Button variant="outline" disabled={update.isPending} onClick={() => save(undefined)}>
              {m.link_never_expire()}
            </Button>
          )}
          <Button disabled={update.isPending} onClick={() => (day ? save(day) : setMissing(true))}>
            {m.common_save()}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
