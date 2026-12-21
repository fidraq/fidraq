import { browserTimeZone, useTimeZone } from "@/core/timezone"
import { dayFromCalendar, endOfDayIn, zoneLabel } from "@/lib/time"
import { getLocale } from "@/paraglide/runtime"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

export function ExpiryNote({ day }: { day: Date | undefined }) {
  const { zone } = useTimeZone()
  const when = day ? new Intl.DateTimeFormat(getLocale(), { year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", timeZone: zone, timeZoneName: "shortOffset", numberingSystem: "latn" }).format(endOfDayIn(dayFromCalendar(day), zone)) : undefined
  return (
    <span className="grid gap-0.5 text-sm text-muted-foreground">
      {when ? <span className="text-foreground">{m.link_expiry_at({ when: isolate(when) })}</span> : <span>{m.link_expiry_body()}</span>}
      {zone !== browserTimeZone && <span className="text-xs">{m.link_expiry_zone_note({ zone: isolate(zoneLabel(zone)) })}</span>}
    </span>
  )
}
