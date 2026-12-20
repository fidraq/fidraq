import { useRouterState } from "@tanstack/react-router"
import { cn } from "cn"
import { AccountFrame } from "@/components/app/AccountFrame"
import { Skeletonize } from "@/components/app/Skeletonize"
import { PageHeader } from "@/components/app/states"
import { placeholderWorkspace } from "@/core/placeholders"
import { m } from "@/paraglide/messages"

export function BootScreen() {
  return (
    <div className="grid min-h-svh place-items-center bg-background" role="status" aria-label={m.loading()}>
      <img src="/favicon.svg" alt="" className="size-10 animate-pulse motion-reduce:animate-none" />
    </div>
  )
}

export function AppShellPending() {
  return (
    <Skeletonize loading>
      <AccountFrame workspace={placeholderWorkspace()} account={placeholderWorkspace().organizations[0].accounts[0]}>
        <PageHeader title={m.loading()} />
      </AccountFrame>
    </Skeletonize>
  )
}

export function NavigationProgress() {
  const pending = useRouterState({ select: (s) => s.status === "pending" })
  return (
    <div
      aria-hidden
      className={cn("pointer-events-none fixed inset-x-0 top-0 z-50 h-0.5 overflow-hidden transition-opacity", pending ? "opacity-100 delay-150 duration-200" : "opacity-0 delay-0 duration-150")}
    >
      {pending && <div className="h-full w-1/3 animate-[progress_1.1s_ease-in-out_infinite] bg-primary rtl:[animation-direction:reverse] motion-reduce:w-full motion-reduce:animate-none" />}
    </div>
  )
}
