import type { ReactNode } from "react"
import { Flask } from "@phosphor-icons/react"
import { m } from "@/paraglide/messages"

export function TestFrame({ action }: { action?: ReactNode }) {
  return (
    <div role="region" aria-label={m.test_mode()} className="relative z-40 flex h-test-frame shrink-0 items-center gap-4 bg-test-frame px-5 text-test-frame-foreground">
      <span className="flex shrink-0 items-center gap-1.5 text-sm font-semibold">
        <Flask className="size-4" />
        {m.test_mode()}
      </span>
      <span className="hidden min-w-0 flex-1 truncate text-center text-sm md:block">{m.test_frame_message()}</span>
      <span className="ms-auto flex shrink-0 md:ms-0 [&_[data-slot=button]]:bg-test-frame-foreground [&_[data-slot=button]]:text-test-frame [&_[data-slot=button]]:hover:bg-test-frame-foreground/85">{action}</span>
      <span aria-hidden className="pointer-events-none absolute start-0 top-full size-3 bg-[radial-gradient(circle_at_100%_100%,transparent_0.75rem,var(--test-frame)_calc(0.75rem+0.5px))] rtl:bg-[radial-gradient(circle_at_0%_100%,transparent_0.75rem,var(--test-frame)_calc(0.75rem+0.5px))]" />
      <span aria-hidden className="pointer-events-none absolute end-0 top-full size-3 bg-[radial-gradient(circle_at_0%_100%,transparent_0.75rem,var(--test-frame)_calc(0.75rem+0.5px))] rtl:bg-[radial-gradient(circle_at_100%_100%,transparent_0.75rem,var(--test-frame)_calc(0.75rem+0.5px))]" />
    </div>
  )
}
