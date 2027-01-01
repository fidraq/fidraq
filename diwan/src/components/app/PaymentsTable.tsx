import { useState } from "react"
import { Link, useNavigate, useParams } from "@tanstack/react-router"
import type { PaymentIntent } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { IntentState } from "@/components/app/IntentState"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatShortDateTime, formatMoney } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { useTimeZone } from "@/core/timezone"

export function PaymentsTable({ intents }: { intents: PaymentIntent[] }) {
  useTimeZone()
  const [now] = useState(() => new Date())
  const { accountId = "", mode } = useParams({ strict: false })
  const navigate = useNavigate()
  const open = (intent: PaymentIntent) => void navigate({ to: "/$accountId/{-$mode}/payments/$paymentId", params: { accountId, mode, paymentId: intent.id } })
  return (
    <>
      <Table className="max-md:hidden">
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead>{m.payments_amount()}</TableHead>
            <TableHead>{m.payments_status()}</TableHead>
            <TableHead>{m.payments_description()}</TableHead>
            <TableHead>{m.payments_customer()}</TableHead>
            <TableHead className="text-end">{m.payments_date()}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {intents.map((intent) => (
            <TableRow key={intent.id} className="cursor-pointer" onClick={() => open(intent)}>
              <TableCell>
                <Link
                  to="/$accountId/{-$mode}/payments/$paymentId"
                  params={{ accountId, mode, paymentId: intent.id }}
                  className="font-semibold tabular-nums outline-none focus-visible:underline"
                  onClick={(e) => e.stopPropagation()}
                >
                  {formatMoney(intent.amount, intent.currencyCode)}
                </Link>
              </TableCell>
              <TableCell>
                <IntentState state={intent.state} />
              </TableCell>
              <TableCell className="max-w-64 truncate">{intent.description}</TableCell>
              <TableCell className="max-w-56 truncate text-muted-foreground">{intent.customerDetails?.email}</TableCell>
              <TableCell className="text-end text-muted-foreground tabular-nums">{formatShortDateTime(intent.createTime, now)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <ul className="divide-y border-y md:hidden">
        {intents.map((intent) => (
          <li key={intent.id}>
            <Link to="/$accountId/{-$mode}/payments/$paymentId" params={{ accountId, mode, paymentId: intent.id }} className="flex flex-col gap-1 py-3">
              <span className="flex items-center justify-between gap-3">
                <span className="font-semibold tabular-nums">{formatMoney(intent.amount, intent.currencyCode)}</span>
                <IntentState state={intent.state} />
              </span>
              <span className="flex items-center justify-between gap-3 text-sm text-muted-foreground">
                <span className="truncate">{intent.description || intent.customerDetails?.email}</span>
                <span className="shrink-0 tabular-nums">{formatShortDateTime(intent.createTime, now)}</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </>
  )
}
