import type { ReactNode } from "react"
import { Wordmark } from "@/components/app/Logo"
import { ThemePicker } from "@/components/app/ThemePicker"
import { Button } from "@/components/ui/button"
import { useLanguage } from "@/components/LanguageProvider"
import { m } from "@/paraglide/messages"

export function AuthFrame({ children }: { children: ReactNode }) {
  const { locale, changeLanguage } = useLanguage()
  return (
    <div className="flex min-h-svh flex-col bg-background">
      <div className="flex flex-1 flex-col px-6 py-6 sm:px-10">
        <header className="flex items-center justify-between gap-4">
          <Wordmark className="h-6" />
          <div className="flex items-center gap-2">
            <Button variant="ghost" size="sm" onClick={() => changeLanguage(locale === "ar" ? "en" : "ar")}>
              <span lang={locale === "ar" ? "en" : "ar"}>{m.language_switch()}</span>
            </Button>
            <ThemePicker />
          </div>
        </header>
        <main className="flex flex-1 items-center justify-center py-16">
          <div className="w-full max-w-90">{children}</div>
        </main>
      </div>
    </div>
  )
}
