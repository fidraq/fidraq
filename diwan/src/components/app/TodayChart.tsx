import { useId, useState, type PointerEvent } from "react"
import { formatMoney } from "@/lib/format"
import { fractionDigits } from "@/lib/money"
import { getLocale } from "@/paraglide/runtime"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

const width = 720
const height = 200
const top = 12
const bottom = 24

function hourLabel(hour: number, minute = 0) {
  return new Intl.DateTimeFormat(getLocale(), { hour: "numeric", minute: "2-digit", timeZone: "UTC", numberingSystem: "latn" }).format(Date.UTC(2000, 0, 1, hour, minute))
}

function cumulative(hours: number[]) {
  const out = [0]
  for (const amount of hours) out.push(out[out.length - 1] + amount)
  return out
}

export function TodayChart({ currency, today, yesterday, currentHour }: { currency: string; today: string[]; yesterday: string[]; currentHour: number }) {
  const id = useId()
  const [hover, setHover] = useState<number | undefined>(undefined)
  const todayTotals = cumulative(today.map(Number)).slice(0, currentHour + 2)
  const yesterdayTotals = cumulative(yesterday.map(Number))
  const max = Math.max(...todayTotals, ...yesterdayTotals, 0)
  const scale = max === 0 ? 1 : max * 1.1
  const x = (i: number) => (i / 24) * width
  const y = (v: number) => top + (1 - v / scale) * (height - top - bottom)
  const path = (values: number[]) => values.map((v, i) => `${i === 0 ? "M" : "L"}${x(i).toFixed(1)},${y(v).toFixed(1)}`).join("")
  const now = todayTotals.length - 1
  const fmt = (v: number) => formatMoney(v.toFixed(fractionDigits(currency) ?? 0), currency)

  const onMove = (e: PointerEvent<SVGSVGElement>) => {
    const box = e.currentTarget.getBoundingClientRect()
    const ratio = (e.clientX - box.left) / box.width
    const rtl = getComputedStyle(e.currentTarget).direction === "rtl"
    setHover(Math.max(0, Math.min(24, Math.round((rtl ? 1 - ratio : ratio) * 24))))
  }

  return (
    <figure className="relative" aria-labelledby={`${id}-caption`}>
      <figcaption id={`${id}-caption`} className="sr-only">
        {m.home_chart_caption({ currency: isolate(currency) })}
      </figcaption>
      <div className="relative">
      <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" className="h-50 w-full overflow-visible rtl:-scale-x-100" onPointerMove={onMove} onPointerLeave={() => setHover(undefined)} aria-hidden>
        <line x1={0} x2={width} y1={y(0)} y2={y(0)} className="stroke-border" strokeWidth={1} vectorEffect="non-scaling-stroke" />
        {max > 0 && <line x1={0} x2={width} y1={y(max)} y2={y(max)} className="stroke-border-subtle" strokeDasharray="2 4" strokeWidth={1} vectorEffect="non-scaling-stroke" />}
        <path d={path(yesterdayTotals)} fill="none" className="stroke-chart-yesterday" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
        <path d={path(todayTotals)} fill="none" className="stroke-chart-today" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
        {hover !== undefined && <line x1={x(hover)} x2={x(hover)} y1={top} y2={y(0)} className="stroke-muted-foreground/40" strokeWidth={1} vectorEffect="non-scaling-stroke" />}
      </svg>
      <span aria-hidden className="pointer-events-none absolute size-2.5 -translate-1/2 rounded-full rtl:translate-x-1/2 bg-chart-today ring-2 ring-background" style={{ insetInlineStart: `${(now / 24) * 100}%`, top: `${(y(todayTotals[now]) / height) * 100}%` }} />
      {hover !== undefined && (
        <>
          {hover <= now && <span aria-hidden className="pointer-events-none absolute size-2 -translate-1/2 rounded-full rtl:translate-x-1/2 bg-chart-today ring-2 ring-background" style={{ insetInlineStart: `${(hover / 24) * 100}%`, top: `${(y(todayTotals[hover]) / height) * 100}%` }} />}
          <span aria-hidden className="pointer-events-none absolute size-2 -translate-1/2 rounded-full rtl:translate-x-1/2 bg-chart-yesterday ring-2 ring-background" style={{ insetInlineStart: `${(hover / 24) * 100}%`, top: `${(y(yesterdayTotals[hover]) / height) * 100}%` }} />
          <div
            aria-hidden
            className="pointer-events-none absolute top-0 z-10 w-max rounded-lg bg-popover px-3 py-2 text-xs text-popover-foreground shadow-float"
            style={hover > 16 ? { insetInlineEnd: `${100 - (hover / 24) * 100}%`, marginInlineEnd: 12 } : { insetInlineStart: `${(hover / 24) * 100}%`, marginInlineStart: 12 }}
          >
            <div className="mb-1 font-medium">{hover === 24 ? hourLabel(23, 59) : hourLabel(hover)}</div>
            {hover <= now && (
              <div className="flex items-center gap-2">
                <span className="h-0.5 w-3 rounded-full bg-chart-today" />
                <span className="flex-1 text-muted-foreground">{m.home_today()}</span>
                <span className="font-medium tabular-nums">{fmt(todayTotals[hover])}</span>
              </div>
            )}
            <div className="flex items-center gap-2">
              <span className="h-0.5 w-3 rounded-full bg-chart-yesterday" />
              <span className="flex-1 text-muted-foreground">{m.home_yesterday()}</span>
              <span className="ms-4 font-medium tabular-nums">{fmt(yesterdayTotals[hover])}</span>
            </div>
          </div>
        </>
      )}
      </div>
      <div aria-hidden className="mt-1 flex justify-between text-xs text-muted-foreground tabular-nums">
        <span>{hourLabel(0)}</span>
        <span>{hourLabel(12)}</span>
        <span>{hourLabel(23, 59)}</span>
      </div>
      <div className="sr-only">
      <table>
        <caption>{m.home_chart_caption({ currency: isolate(currency) })}</caption>
        <thead>
          <tr>
            <th scope="col">{m.home_hour()}</th>
            <th scope="col">{m.home_today()}</th>
            <th scope="col">{m.home_yesterday()}</th>
          </tr>
        </thead>
        <tbody>
          {yesterday.map((amount, hour) => (
            <tr key={hour}>
              <th scope="row">{hourLabel(hour)}</th>
              <td>{hour <= currentHour ? formatMoney(today[hour], currency) : ""}</td>
              <td>{formatMoney(amount, currency)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      </div>
    </figure>
  )
}
