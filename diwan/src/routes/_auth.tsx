import { createFileRoute, Outlet, redirect } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { isSignedOut } from "@/core/session/session"
import { AuthFrame } from "@/components/app/AuthFrame"

export const Route = createFileRoute("/_auth")({
  beforeLoad: async ({ context }) => {
    try {
      await context.queryClient.ensureQueryData(workspaceQuery())
    } catch (err) {
      if (isSignedOut(err)) return
      throw err
    }
    throw redirect({ to: "/" })
  },
  pendingComponent: () => <AuthFrame>{null}</AuthFrame>,
  pendingMs: 0,
  pendingMinMs: 0,
  component: () => (
    <AuthFrame>
      <Outlet />
    </AuthFrame>
  ),
})
