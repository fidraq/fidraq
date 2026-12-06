import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt"
import { getLocale } from "@/paraglide/runtime"

export function formatMoney(amount: string, currency: string): string {
  return new Intl.NumberFormat(getLocale(), { style: "currency", currency }).format(Number(amount))
}

export function formatDateTime(at: Timestamp | undefined): string {
  if (!at) return ""
  return new Intl.DateTimeFormat(getLocale(), { dateStyle: "medium", timeStyle: "short" }).format(timestampDate(at))
}
