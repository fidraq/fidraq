import { createFileRoute, Outlet, redirect } from "@tanstack/react-router"
import { useSessionStore } from "@/core/session/store"
import { workspaceQuery } from "@/core/api/queries"

export const Route = createFileRoute("/_app")({
  beforeLoad: () => {
    if (!useSessionStore.getState().isAuthenticated) throw redirect({ to: "/sign-in" })
  },
  loader: ({ context }) => context.queryClient.ensureQueryData(workspaceQuery()),
  component: Outlet,
})
