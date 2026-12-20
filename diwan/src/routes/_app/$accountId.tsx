import { createFileRoute, notFound, Outlet } from "@tanstack/react-router"
import { AccountFrame } from "@/components/app/AccountFrame"
import { workspaceQuery } from "@/core/api/queries"
import { useWorkspaceStore } from "@/core/workspace/store"
import { useCurrentAccount } from "@/core/workspace/current"

export const Route = createFileRoute("/_app/$accountId")({
  beforeLoad: async ({ context, params }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    if (!workspace.organizations.some((o) => o.accounts.some((a) => a.id === params.accountId))) throw notFound()
  },
  onEnter: ({ params }) => useWorkspaceStore.getState().actions.remember(params.accountId),
  component: AccountLayout,
})

function AccountLayout() {
  const { workspace, account } = useCurrentAccount()
  return (
    <AccountFrame workspace={workspace} account={account}>
      <Outlet />
    </AccountFrame>
  )
}
