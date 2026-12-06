import { createFileRoute, Outlet, redirect } from "@tanstack/react-router"
import { useSessionStore } from "@/core/session/store"

export const Route = createFileRoute("/_auth")({
  beforeLoad: () => {
    if (useSessionStore.getState().isAuthenticated) throw redirect({ to: "/" })
  },
  component: AuthLayout,
})

function AuthLayout() {
  return (
    <div className="flex min-h-screen items-center justify-center bg-muted p-4">
      <div className="w-full max-w-md space-y-8 rounded-xl border bg-background p-8">
        <Outlet />
      </div>
    </div>
  )
}
