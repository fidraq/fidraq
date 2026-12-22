import { currentTimeZone } from "@/core/timezone"

export { allZones, modernZone, zoneSearchText } from "@/core/timezone"

export interface Day {
  year: number
  month: number
  day: number
}

function parts(instant: Date, timeZone: string) {
  const out: Record<string, number> = {}
  for (const p of new Intl.DateTimeFormat("en-US", { timeZone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }).formatToParts(instant)) {
    if (p.type !== "literal") out[p.type] = Number(p.value)
  }
  return out
}

export function offsetMinutes(instant: Date, timeZone = currentTimeZone()) {
  const p = parts(instant, timeZone)
  const asUTC = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second)
  return Math.round((asUTC - Math.floor(instant.getTime() / 1000) * 1000) / 60000)
}

export function hourOf(instant: Date, timeZone = currentTimeZone()) {
  return parts(instant, timeZone).hour
}

export function dayOf(instant: Date, timeZone = currentTimeZone()): Day {
  const p = parts(instant, timeZone)
  return { year: p.year, month: p.month, day: p.day }
}

export function zonedInstant(day: Day, hour: number, minute: number, second: number, ms: number, timeZone = currentTimeZone()) {
  const wall = Date.UTC(day.year, day.month - 1, day.day, hour, minute, second, ms)
  let guess = wall - offsetMinutes(new Date(wall), timeZone) * 60000
  guess = wall - offsetMinutes(new Date(guess), timeZone) * 60000
  return new Date(guess)
}

export function endOfDayIn(day: Day, timeZone = currentTimeZone()) {
  return zonedInstant(day, 23, 59, 59, 999, timeZone)
}

export function calendarDate(day: Day) {
  return new Date(day.year, day.month - 1, day.day)
}

export function dayFromCalendar(date: Date): Day {
  return { year: date.getFullYear(), month: date.getMonth() + 1, day: date.getDate() }
}

export function zoneLabel(zone: string) {
  return zone.replaceAll("_", " ").replaceAll("/", " / ")
}

export function formatOffset(minutes: number) {
  const sign = minutes < 0 ? "−" : "+"
  const abs = Math.abs(minutes)
  const hours = String(Math.floor(abs / 60)).padStart(2, "0")
  const rest = String(abs % 60).padStart(2, "0")
  return `UTC${sign}${hours}:${rest}`
}
