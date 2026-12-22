import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt"
import { getLocale } from "@/paraglide/runtime"
import { currentTimeZone } from "@/core/timezone"
import { dayOf } from "@/lib/time"

const decimal = /^-?\d+(\.\d+)?$/

export function intlLocale(locale: string = getLocale()): string {
  return `${locale}-u-nu-latn`
}

function isDecimal(amount: string): amount is Intl.StringNumericLiteral {
  return decimal.test(amount)
}

export function formatMoney(amount: string, currency: string): string {
  if (!isDecimal(amount)) throw new Error(`amount ${amount} is not a decimal number`)
  const digits = amount.split(".")[1]?.length ?? 0
  return new Intl.NumberFormat(intlLocale(), { style: "currency", currency, minimumFractionDigits: digits, maximumFractionDigits: digits }).format(amount)
}

export function formatDateTime(at: Timestamp | undefined): string {
  if (!at) return ""
  return new Intl.DateTimeFormat(intlLocale(), { dateStyle: "medium", timeStyle: "short", timeZone: currentTimeZone() }).format(timestampDate(at))
}

export function formatShortDateTime(at: Timestamp | undefined, now: Date): string {
  if (!at) return ""
  const date = timestampDate(at)
  const year = dayOf(date).year === dayOf(now).year ? undefined : "numeric"
  return new Intl.DateTimeFormat(intlLocale(), { year, month: "short", day: "numeric", hour: "numeric", minute: "2-digit", timeZone: currentTimeZone() }).format(date)
}

export function formatTime(at: Date): string {
  return new Intl.DateTimeFormat(intlLocale(), { hour: "numeric", minute: "2-digit", timeZone: currentTimeZone() }).format(at)
}
