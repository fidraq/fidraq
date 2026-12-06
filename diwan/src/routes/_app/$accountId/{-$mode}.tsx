import { createFileRoute, notFound, Outlet } from "@tanstack/react-router"
import { modeOf } from "@/core/mode"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/_app/$accountId/{-$mode}")({
  beforeLoad: ({ params }) => {
    const mode = modeOf(params.mode)
    if (!mode) throw notFound()
    return { mode }
  },
  component: ModeLayout,
})

function ModeLayout() {
  const { mode } = Route.useRouteContext()
  return (
    <>
      {mode === "test" && (
        <div role="status" className="bg-amber-100 px-4 py-1.5 text-center text-xs font-medium text-amber-900">
          {m.test_mode_banner()}
        </div>
      )}
      <div className="mx-auto w-full max-w-6xl flex-1 p-6">
        <Outlet />
      </div>
    </>
  )
}
