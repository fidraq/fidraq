import { createFileRoute, Outlet, redirect } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { isSignedOut } from "@/core/session/session"
import { AppShellPending } from "@/components/app/loading"

export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery()).catch((err: unknown) => {
      if (isSignedOut(err)) throw redirect({ to: "/sign-in" })
      throw err
    })
    if (workspace.organizations.length === 0) throw redirect({ to: "/welcome", replace: true })
  },
  component: Outlet,
  pendingComponent: AppShellPending,
  pendingMs: 0,
  pendingMinMs: 0,
})
