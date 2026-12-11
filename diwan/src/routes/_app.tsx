import { createFileRoute, Outlet, redirect } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { isSignedOut } from "@/core/session/session"

export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context }) => {
    try {
      await context.queryClient.ensureQueryData(workspaceQuery())
    } catch (err) {
      if (isSignedOut(err)) throw redirect({ to: "/sign-in" })
      throw err
    }
  },
  component: Outlet,
})
