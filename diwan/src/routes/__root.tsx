import { lazy, Suspense } from "react"
import { createRootRouteWithContext, Outlet } from "@tanstack/react-router"
import type { QueryClient } from "@tanstack/react-query"
import { LanguageProvider } from "@/components/LanguageProvider"
import { TooltipProvider } from "@/components/ui/tooltip"

const Devtools = import.meta.env.DEV ? lazy(() => import("@/components/app/Devtools")) : () => null

export const Route = createRootRouteWithContext<{ queryClient: QueryClient }>()({
  component: Root,
})

function Root() {
  return (
    <LanguageProvider>
      <TooltipProvider>
        <Outlet />
        <Suspense>
          <Devtools />
        </Suspense>
      </TooltipProvider>
    </LanguageProvider>
  )
}
