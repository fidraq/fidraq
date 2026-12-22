import { cn } from "cn"
import { wordmarks } from "@fidraq/brand/wordmark"
import { useLanguage } from "@/components/LanguageProvider"
import { m } from "@/paraglide/messages"

export function Wordmark({ className }: { className?: string }) {
  const { locale } = useLanguage()
  const mark = wordmarks[locale]
  return (
    <svg viewBox={mark.viewBox} role="img" aria-label={m.fidraq()} className={cn("h-6 w-auto", className)}>
      <path fill="currentColor" d={mark.ink} />
      <path fill="var(--brand)" d={mark.dot} />
    </svg>
  )
}
