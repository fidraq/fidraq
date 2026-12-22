import { lazy, Suspense } from "react"
import { createRootRouteWithContext, Outlet } from "@tanstack/react-router"
import type { QueryClient } from "@tanstack/react-query"
import { LanguageProvider, useLanguage } from "@/components/LanguageProvider"
import { ThemeProvider } from "@/components/ThemeProvider"
import { TooltipProvider } from "@/components/ui/tooltip"
import { Toaster } from "@/components/ui/sonner"
import { NavigationProgress } from "@/components/app/loading"

const Devtools = import.meta.env.DEV ? lazy(() => import("@/components/app/Devtools")) : () => null

export const Route = createRootRouteWithContext<{ queryClient: QueryClient }>()({
  component: Root,
})

function LocalizedToaster() {
  const { dir } = useLanguage()
  return <Toaster dir={dir} />
}

function Root() {
  return (
    <ThemeProvider>
      <LanguageProvider>
        <TooltipProvider>
          <NavigationProgress />
          <Outlet />
          <LocalizedToaster />
          <Suspense>
            <Devtools />
          </Suspense>
        </TooltipProvider>
      </LanguageProvider>
    </ThemeProvider>
  )
}
