import type { ReactNode } from "react"
import { m } from "@/paraglide/messages"

export function Skeletonize({ loading, children }: { loading: boolean; children: ReactNode }) {
  if (!loading) {
    return (
      <div key="ready" className="contents">
        {children}
      </div>
    )
  }
  return (
    <div key="loading" className="contents" data-skeleton aria-busy="true" aria-label={m.loading()} inert>
      {children}
    </div>
  )
}
