import { createFileRoute, redirect } from "@tanstack/react-router"
import { isSignedOut } from "@/core/session/session"
import { useWorkspaceStore } from "@/core/workspace/store"
import { workspaceQuery } from "@/core/api/queries"
import { m } from "@/paraglide/messages"
import { BootScreen } from "@/components/app/loading"

export const Route = createFileRoute("/")({
  beforeLoad: async ({ context }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery()).catch((err: unknown) => {
      if (isSignedOut(err)) throw redirect({ to: "/sign-in" })
      throw err
    })
    if (workspace.organizations.length === 0) throw redirect({ to: "/welcome", replace: true })
    const accounts = workspace.organizations.flatMap((o) => o.accounts)
    const last = useWorkspaceStore.getState().lastAccountId
    const account = accounts.find((a) => a.id === last) ?? accounts[0]
    if (account) throw redirect({ to: "/$accountId/{-$mode}", params: { accountId: account.id, mode: undefined }, replace: true })
  },
  component: NoAccount,
  pendingComponent: BootScreen,
  pendingMs: 0,
  pendingMinMs: 0,
})

function NoAccount() {
  return (
    <div className="flex min-h-screen flex-col items-center justify-center gap-2 p-6 text-center">
      <h1 className="text-lg font-semibold">{m.no_account_title()}</h1>
      <p className="max-w-sm text-sm text-muted-foreground">{m.no_account_body()}</p>
    </div>
  )
}
