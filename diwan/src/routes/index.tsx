import { createFileRoute, redirect } from "@tanstack/react-router"
import { useSessionStore } from "@/core/session/store"
import { useWorkspaceStore } from "@/core/workspace/store"
import { workspaceQuery } from "@/core/api/queries"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/")({
  beforeLoad: async ({ context }) => {
    if (!useSessionStore.getState().isAuthenticated) throw redirect({ to: "/sign-in" })
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    const accounts = workspace.organizations.flatMap((o) => o.accounts)
    const last = useWorkspaceStore.getState().lastAccountId
    const account = accounts.find((a) => a.id === last) ?? accounts[0]
    if (account) throw redirect({ to: "/$accountId/{-$mode}", params: { accountId: account.id, mode: undefined }, replace: true })
  },
  component: NoAccount,
})

function NoAccount() {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-2 p-6 text-center">
      <h1 className="text-lg font-semibold">{m.no_account_title()}</h1>
      <p className="max-w-sm text-sm text-muted-foreground">{m.no_account_body()}</p>
    </div>
  )
}
