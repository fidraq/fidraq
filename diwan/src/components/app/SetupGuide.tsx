import { useState } from "react"
import { Link, useParams } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"
import { CaretDown, CheckCircle, Circle } from "@phosphor-icons/react"
import { cn } from "cn"
import { listGateways } from "@/gen/fidraq/dashboard/gateway/v1/gateway-GatewayService_connectquery"
import { listPaymentIntents } from "@/gen/fidraq/payments/v1/payment_intents-PaymentIntentService_connectquery"
import { listPaymentLinks } from "@/gen/fidraq/payments/v1/payment_links-PaymentLinkService_connectquery"
import { PaymentIntent_State } from "@/gen/fidraq/payments/v1/types_pb"
import { queryOf } from "@/core/api/queries"
import { gatewayEnvironment, paymentsEnvironment, segmentOf } from "@/core/mode"
import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { m } from "@/paraglide/messages"

type Destination = "/$accountId/{-$mode}/settings/gateways" | "/$accountId/{-$mode}/payments" | "/$accountId/{-$mode}/links/new"

export interface SetupStep {
  id: string
  title: string
  body: string
  action: string
  to: Destination
  live: boolean
  done: boolean
}

function useSteps(accountId: string): SetupStep[] | undefined {
  const testGateways = useQuery(queryOf(listGateways, { accountId, environment: gatewayEnvironment("test"), pageSize: 50 }))
  const liveGateways = useQuery(queryOf(listGateways, { accountId, environment: gatewayEnvironment("live"), pageSize: 50 }))
  const paid = useQuery(queryOf(listPaymentIntents, { accountId, environment: paymentsEnvironment("test"), states: [PaymentIntent_State.SUCCEEDED], pageSize: 1 }))
  const testLinks = useQuery(queryOf(listPaymentLinks, { accountId, environment: paymentsEnvironment("test"), pageSize: 1 }))
  const liveLinks = useQuery(queryOf(listPaymentLinks, { accountId, environment: paymentsEnvironment("live"), pageSize: 1 }))
  if (!testGateways.data || !liveGateways.data || !paid.data || !testLinks.data || !liveLinks.data) return undefined
  return [
    { id: "gateway", title: m.setup_connect_gateway(), body: m.setup_connect_gateway_body(), action: m.setup_connect_gateway_action(), to: "/$accountId/{-$mode}/settings/gateways", live: false, done: testGateways.data.gateways.some((g) => g.routedCurrencyCodes.length > 0) },
    { id: "payment", title: m.setup_test_payment(), body: m.setup_test_payment_body(), action: m.setup_test_payment_action(), to: "/$accountId/{-$mode}/payments", live: false, done: paid.data.paymentIntents.length > 0 },
    { id: "link", title: m.setup_create_link(), body: m.setup_create_link_body(), action: m.setup_create_link_action(), to: "/$accountId/{-$mode}/links/new", live: false, done: testLinks.data.paymentLinks.length + liveLinks.data.paymentLinks.length > 0 },
    { id: "live", title: m.setup_go_live(), body: m.setup_go_live_body(), action: m.setup_go_live_action(), to: "/$accountId/{-$mode}/settings/gateways", live: true, done: liveGateways.data.gateways.some((g) => g.routedCurrencyCodes.length > 0) },
  ]
}

function Ring({ done, total }: { done: number; total: number }) {
  const r = 6
  const length = 2 * Math.PI * r
  return (
    <svg viewBox="0 0 16 16" className="size-4 -rotate-90 rtl:scale-y-[-1]" aria-hidden>
      <circle cx="8" cy="8" r={r} fill="none" strokeWidth="2.5" className="stroke-border" />
      <circle cx="8" cy="8" r={r} fill="none" strokeWidth="2.5" strokeLinecap="round" className="stroke-primary transition-[stroke-dashoffset] duration-500" strokeDasharray={length} strokeDashoffset={length * (1 - done / total)} />
    </svg>
  )
}

export function SetupGuide() {
  const { accountId = "" } = useParams({ strict: false })
  const steps = useSteps(accountId)
  if (!steps || steps.every((s) => s.done)) return null
  return <SetupGuideView accountId={accountId} steps={steps} />
}

export function SetupGuideView({ accountId, steps, defaultOpen = false }: { accountId: string; steps: SetupStep[]; defaultOpen?: boolean }) {
  const [open, setOpen] = useState(defaultOpen)
  const [expanded, setExpanded] = useState<string | undefined>(undefined)
  const done = steps.filter((s) => s.done).length
  const shown = expanded ?? steps.find((s) => !s.done)?.id
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant="outline" size="sm" className="gap-2 rounded-full ps-2.5 max-sm:hidden">
          <Ring done={done} total={steps.length} />
          {m.setup_guide_title()}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={8} className="w-96 gap-0 p-0">
        <div className="px-5 pt-5 pb-4">
          <h2 className="text-card-title">{m.setup_guide_title()}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{m.setup_guide_body()}</p>
          <div className="mt-4 flex items-center gap-3">
            <div className="h-1 flex-1 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={steps.length} aria-valuenow={done} aria-label={m.setup_progress({ done, total: steps.length })}>
              <div className="h-full rounded-full bg-primary transition-[width] duration-500" style={{ width: `${(done / steps.length) * 100}%` }} />
            </div>
            <span className="text-xs text-muted-foreground tabular-nums">{m.setup_progress({ done, total: steps.length })}</span>
          </div>
        </div>
        <ul className="border-t border-border-subtle p-2">
          {steps.map((step) => {
            const isOpen = shown === step.id
            return (
              <li key={step.id} className={cn("rounded-lg", isOpen && "bg-muted/60")}>
                <button type="button" aria-expanded={isOpen} onClick={() => setExpanded(isOpen ? "" : step.id)} className="flex h-10 w-full items-center gap-3 rounded-lg px-3 text-start text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">
                  {step.done ? <CheckCircle weight="fill" className="size-5 shrink-0 text-primary" /> : <Circle className="size-5 shrink-0 text-muted-foreground/60" />}
                  <span className={cn("flex-1 font-medium", step.done && "text-muted-foreground line-through decoration-muted-foreground/40")}>{step.title}</span>
                  {step.done && <span className="sr-only">{m.setup_step_done()}</span>}
                  <CaretDown className={cn("size-3.5 text-muted-foreground transition-transform", isOpen && "rotate-180")} />
                </button>
                {isOpen && (
                  <div className="ps-11 pe-3 pb-3">
                    <p className="text-sm text-muted-foreground">{step.body}</p>
                    {!step.done && (
                      <Button asChild size="sm" className="mt-3">
                        <Link to={step.to} params={{ accountId, mode: segmentOf(step.live ? "live" : "test") }} onClick={() => setOpen(false)}>
                          {step.action}
                        </Link>
                      </Button>
                    )}
                  </div>
                )}
              </li>
            )
          })}
        </ul>
      </PopoverContent>
    </Popover>
  )
}
