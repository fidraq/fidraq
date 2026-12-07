import { lazy, Suspense } from "react"
import { createFileRoute, notFound } from "@tanstack/react-router"

const Catalogue = import.meta.env.DEV ? lazy(() => import("@/dev/Catalogue")) : () => null

export const Route = createFileRoute("/dev/catalogue")({
  beforeLoad: () => {
    if (!import.meta.env.DEV) throw notFound()
  },
  component: CataloguePage,
})

function CataloguePage() {
  return (
    <Suspense>
      <Catalogue />
    </Suspense>
  )
}
