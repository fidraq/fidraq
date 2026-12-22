import { createFileRoute, notFound, Outlet } from "@tanstack/react-router"
import { modeOf } from "@/core/mode"

export const Route = createFileRoute("/_app/$accountId/{-$mode}")({
  beforeLoad: ({ params }) => {
    const mode = modeOf(params.mode)
    if (!mode) throw notFound()
    return { mode }
  },
  component: ModeLayout,
})

function ModeLayout() {
  return <Outlet />
}
