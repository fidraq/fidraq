import type { ReactNode } from "react"
import { Link, useRouter, type ErrorComponentProps } from "@tanstack/react-router"
import { useQueryErrorResetBoundary } from "@tanstack/react-query"
import { useEffect, useRef, useState } from "react"
import "@fidraq/brand/stray.css"
import { attachStray, strayMarkup } from "@fidraq/brand/stray"
import { WarningCircle } from "@phosphor-icons/react"
import { Button } from "@/components/ui/button"
import { problemOf } from "@/core/errors"
import { useLanguage } from "@/components/LanguageProvider"
import { m } from "@/paraglide/messages"

export function PageError({ error }: ErrorComponentProps) {
  const router = useRouter()
  const queryReset = useQueryErrorResetBoundary()
  useEffect(() => {
    queryReset.reset()
  }, [queryReset])
  return (
    <Centered>
      <WarningCircle className="size-8 text-destructive" />
      <p className="text-sm text-muted-foreground">{problemOf(error).message}</p>
      <Button variant="outline" onClick={() => void router.invalidate()}>
        {m.common_retry()}
      </Button>
    </Centered>
  )
}

export function PageNotFound() {
  const { locale } = useLanguage()
  const stage = useRef<HTMLDivElement>(null)
  const [home, setHome] = useState(false)
  useEffect(() => {
    const root = stage.current
    return root ? attachStray(root, locale, () => setHome(true)) : undefined
  }, [locale])
  return (
    <Centered>
      <div ref={stage} className="w-full max-w-72" dangerouslySetInnerHTML={{ __html: strayMarkup(locale, { label: m.not_found_nudge() }) }} />
      <div className="flex max-w-md flex-col gap-2">
        <h1 className="text-section">{m.not_found_title()}</h1>
        <p className="text-sm text-muted-foreground">{m.not_found_body()}</p>
        <p className="text-sm text-muted-foreground" aria-live="polite">
          {home ? m.not_found_found() : m.not_found_stray()}
        </p>
      </div>
      <Button asChild>
        <Link to="/">{m.not_found_home()}</Link>
      </Button>
    </Centered>
  )
}

export function PageHeader({ title, actions, children }: { title: ReactNode; actions?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-col gap-4 pt-2 pb-6">
      <div className="flex items-center justify-between gap-4">
        <h1 className="min-w-0 text-title break-words">{title}</h1>
        {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
      </div>
      {children}
    </div>
  )
}

export function EmptyState({ title, body, action }: { title: string; body: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-1 rounded-lg bg-muted px-6 py-16 text-center">
      <p className="text-card-title">{title}</p>
      <p className="max-w-sm text-sm text-muted-foreground">{body}</p>
      {action && <div className="mt-3">{action}</div>}
    </div>
  )
}

function Centered({ children }: { children: ReactNode }) {
  return <div className="flex min-h-[60vh] flex-col items-center justify-center gap-4 p-6 text-center">{children}</div>
}
