import type { ComponentProps } from "react"
import { ar, enUS } from "react-day-picker/locale"
import { Calendar } from "@/components/ui/calendar"
import { useLanguage } from "@/components/LanguageProvider"
import { getLocale } from "@/paraglide/runtime"
import { intlLocale } from "@/lib/format"

export function LocalCalendar(props: ComponentProps<typeof Calendar>) {
  const { dir } = useLanguage()
  const locale = getLocale()
  return (
    <Calendar
      locale={locale === "ar" ? ar : enUS}
      dir={dir}
      numerals="latn"
      formatters={{ formatWeekdayName: (date) => date.toLocaleDateString(intlLocale(locale), { weekday: locale === "ar" ? "narrow" : "short" }) }}
      {...props}
    />
  )
}
