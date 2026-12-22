import { useState } from "react"
import { createFileRoute, Link } from "@tanstack/react-router"
import { ArrowRight, CheckCircle, Clock, CurrencyCircleDollar, WarningCircle } from "@phosphor-icons/react"
import { getActivitySummary } from "@fidraq/proto/fidraq/dashboard/activity/v1/activity-ActivityService_connectquery"
import { Environment as ActivityEnvironment } from "@fidraq/proto/fidraq/dashboard/activity/v1/activity_pb"
import { listPaymentIntents } from "@fidraq/proto/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { queryOf } from "@/core/api/queries"
import { paymentsEnvironment, type Mode } from "@/core/mode"
import { currentTimeZone, useTimeZone } from "@/core/timezone"
import { PageHeader } from "@/components/app/states"
import { PaymentsTable } from "@/components/app/PaymentsTable"
import { TodayChart } from "@/components/app/TodayChart"
import { TimeZoneDialog } from "@/components/app/TimeZoneDialog"
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { formatMoney } from "@/lib/format"
import { hourOf, zoneLabel } from "@/lib/time"
import { paymentSettingsQuery, useCurrencies } from "@/hooks/use-currencies"
import { m } from "@/paraglide/messages"
import { CurrencyFlag } from "@/components/app/CurrencyFlag"
import { Skeletonize } from "@/components/app/Skeletonize"
import { useLoaded } from "@/hooks/use-loaded"
import { placeholderIntentList, placeholderSummary } from "@/core/placeholders"

const summaryQuery = (accountId: string, mode: Mode, timeZone: string) =>
  queryOf(getActivitySummary, { accountId, environment: mode === "test" ? ActivityEnvironment.TEST : ActivityEnvironment.LIVE, timeZone })
const recentQuery = (accountId: string, mode: Mode) => queryOf(listPaymentIntents, { accountId, environment: paymentsEnvironment(mode), pageSize: 6 })

export const Route = createFileRoute("/_app/$accountId/{-$mode}/")({
  loader: ({ context, params }) => {
    void context.queryClient.prefetchQuery(summaryQuery(params.accountId, context.mode, currentTimeZone()))
    void context.queryClient.prefetchQuery(recentQuery(params.accountId, context.mode))
    void context.queryClient.prefetchQuery(paymentSettingsQuery(params.accountId, context.mode))
  },
  component: Home,
})

function Home() {
  const { accountId, mode: segment } = Route.useParams()
  const { mode } = Route.useRouteContext()
  const { zone } = useTimeZone()
  const [picked, setPicked] = useState<string | undefined>(undefined)
  const [pickingZone, setPickingZone] = useState(false)
  const { currencies, defaultCurrency } = useCurrencies(accountId, mode)
  const { data: summary, loading: summaryLoading, updatedAt } = useLoaded(summaryQuery(accountId, mode, zone), () => placeholderSummary(zone, defaultCurrency), { refetchInterval: 60_000 })
  const { data: recent, loading: recentLoading } = useLoaded(recentQuery(accountId, mode), () => placeholderIntentList(6))
  const currency = summary.currencies.find((c) => c.currencyCode === picked) ?? summary.currencies.find((c) => c.currencyCode === defaultCurrency) ?? summary.currencies.at(0)
  const chartCurrency = currency?.currencyCode ?? defaultCurrency
  const currentHour = hourOf(new Date(updatedAt), zone)
  const flat = Array.from({ length: 24 }, () => "0")

  return (
    <>
      <PageHeader title={m.home_title()} />
      {currencies.length > 1 && defaultCurrency === "" && (
        <Alert className="mb-6">
          <CurrencyCircleDollar />
          <AlertTitle>{m.default_currency_missing_title()}</AlertTitle>
          <AlertDescription>{m.default_currency_missing_body()}</AlertDescription>
          <AlertAction>
            <Button asChild size="sm" variant="outline">
              <Link to="/$accountId/{-$mode}/settings/gateways" params={{ accountId, mode: segment }}>
                {m.default_currency_missing_action()}
              </Link>
            </Button>
          </AlertAction>
        </Alert>
      )}
      <section aria-labelledby="today" className="flex flex-col gap-4">
        <div className="flex items-center justify-between gap-4">
          <h2 id="today" className="text-section">{m.home_today()}</h2>
          <Button variant="ghost" size="sm" className="gap-1.5 text-muted-foreground" onClick={() => setPickingZone(true)}>
            <Clock />
            <span dir="ltr">{zoneLabel(summary.timeZone)}</span>
          </Button>
        </div>
        <Skeletonize loading={summaryLoading}>
        <div className="grid gap-8 border-y border-border-subtle py-6 lg:grid-cols-[minmax(0,1fr)_17rem] lg:gap-0">
          <div className="min-w-0 lg:border-e lg:border-border-subtle lg:pe-8">
            <div className="flex flex-wrap items-start gap-x-10 gap-y-4">
              <div>
                <div className="flex items-center gap-2 text-sm text-muted-foreground">
                  <span aria-hidden className="h-0.5 w-3 rounded-full bg-chart-today" />
                  {m.home_gross_volume()}
                  {summary.currencies.length > 1 && currency && (
                    <Select value={currency.currencyCode} onValueChange={setPicked}>
                      <SelectTrigger size="sm" aria-label={m.link_currency()} className="h-6 gap-1 border-0 px-1.5 shadow-none">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {summary.currencies.map((c) => (
                          <SelectItem key={c.currencyCode} value={c.currencyCode}>
                            <CurrencyFlag currency={c.currencyCode} className="size-3.5" />
                            {c.currencyCode}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                </div>
                <p className="mt-1 text-2xl font-semibold tracking-tight tabular-nums">{currency ? formatMoney(currency.todayAmount, currency.currencyCode) : "—"}</p>
              </div>
              <div>
                <div className="flex items-center gap-2 text-sm text-muted-foreground">
                  <span aria-hidden className="h-0.5 w-3 rounded-full bg-chart-yesterday" />
                  {m.home_yesterday()}
                </div>
                <p className="mt-1 text-2xl font-normal tracking-tight text-muted-foreground tabular-nums">{currency ? formatMoney(currency.yesterdayAmount, currency.currencyCode) : "—"}</p>
              </div>
            </div>
            {chartCurrency !== "" && (
              <div className="mt-6">
                <TodayChart currency={chartCurrency} today={currency?.todayHourlyAmounts ?? flat} yesterday={currency?.yesterdayHourlyAmounts ?? flat} currentHour={currentHour} />
              </div>
            )}
            {!currency && <p className="mt-2 text-sm text-muted-foreground">{m.home_no_payments_yet()}</p>}
          </div>
          <dl className="grid content-start gap-6 lg:ps-8">
            <div>
              <dt className="text-sm text-muted-foreground">{m.home_payments_today()}</dt>
              <dd className="mt-1 text-2xl font-semibold tabular-nums">{currency?.todayCount ?? 0}</dd>
              <dd className="mt-0.5 text-sm text-muted-foreground">{m.home_payments_yesterday({ count: String(currency?.yesterdayCount ?? 0) })}</dd>
            </div>
            <div className="border-t border-border-subtle pt-6">
              <dt className="text-sm text-muted-foreground">{m.home_needs_attention()}</dt>
              {summary.needsAttentionCount > 0 ? (
                <dd className="mt-1">
                  <Link to="/$accountId/{-$mode}/payments" params={{ accountId, mode: segment }} search={{ attention: true }} aria-label={m.home_needs_attention_open({ count: String(summary.needsAttentionCount) })} className="group flex items-center gap-2 text-2xl font-semibold tabular-nums">
                    <WarningCircle weight="fill" className="size-5 text-warning" />
                    {summary.needsAttentionCount}
                    <ArrowRight className="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5 rtl:-scale-x-100 rtl:group-hover:-translate-x-0.5" />
                  </Link>
                  <span className="mt-0.5 block text-sm text-muted-foreground">{m.home_needs_attention_body()}</span>
                </dd>
              ) : (
                <dd className="mt-1 flex items-center gap-2 text-sm">
                  <CheckCircle weight="fill" className="size-4 text-success" />
                  {m.home_all_clear()}
                </dd>
              )}
            </div>
          </dl>
        </div>
        </Skeletonize>
      </section>
      <section aria-labelledby="recent" className="mt-10 flex flex-col gap-4">
        <div className="flex items-center justify-between">
          <h2 id="recent" className="text-section">{m.home_recent()}</h2>
          {!recentLoading && recent.paymentIntents.length > 0 && (
            <Button asChild variant="ghost" size="sm" className="text-primary">
              <Link to="/$accountId/{-$mode}/payments" params={{ accountId, mode: segment }}>
                {m.home_view_all()}
              </Link>
            </Button>
          )}
        </div>
        {recent.paymentIntents.length > 0 ? (
          <Skeletonize loading={recentLoading}>
            <PaymentsTable intents={recent.paymentIntents} />
          </Skeletonize>
        ) : (
          <p className="text-sm text-muted-foreground">{m.home_no_recent()}</p>
        )}
      </section>
      <TimeZoneDialog open={pickingZone} onOpenChange={setPickingZone} />
    </>
  )
}
