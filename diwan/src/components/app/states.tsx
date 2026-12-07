import type { ReactNode } from "react"
import { Link, useRouter, type ErrorComponentProps } from "@tanstack/react-router"
import { useQueryErrorResetBoundary } from "@tanstack/react-query"
import { useEffect } from "react"
import { WarningCircle } from "@phosphor-icons/react"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { problemOf } from "@/core/errors"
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
  return (
    <Centered>
      <h1 className="text-lg font-semibold">{m.not_found_title()}</h1>
      <p className="text-sm text-muted-foreground">{m.not_found_body()}</p>
      <Button asChild variant="outline">
        <Link to="/">{m.not_found_home()}</Link>
      </Button>
    </Centered>
  )
}

export function PagePending() {
  return (
    <div className="space-y-4 p-6">
      <Skeleton className="h-8 w-48" />
      <Skeleton className="h-4 w-80" />
      <Skeleton className="h-64 w-full" />
    </div>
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
