import { useEffect } from "react"
import { createFileRoute, notFound, Outlet, useRouter } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { useWorkspaceStore } from "@/core/workspace/store"
import { SidebarInset, SidebarProvider, SidebarTrigger, useSidebar } from "@/components/ui/sidebar"
import { AppSidebar } from "@/components/app/AppSidebar"

export const Route = createFileRoute("/_app/$accountId")({
  beforeLoad: async ({ context, params }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery())
    const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === params.accountId))
    const account = organization?.accounts.find((a) => a.id === params.accountId)
    if (!organization || !account) throw notFound()
    return { workspace, organization, account }
  },
  onEnter: ({ params }) => useWorkspaceStore.getState().actions.remember(params.accountId),
  component: AccountLayout,
})

function AccountLayout() {
  const { workspace, account } = Route.useRouteContext()
  return (
    <SidebarProvider>
      <CloseMenuOnNavigate />
      <AppSidebar workspace={workspace} account={account} />
      <SidebarInset>
        <header className="flex h-14 items-center gap-2 border-b px-4 md:hidden">
          <SidebarTrigger />
        </header>
        <Outlet />
      </SidebarInset>
    </SidebarProvider>
  )
}

function CloseMenuOnNavigate() {
  const router = useRouter()
  const { setOpenMobile } = useSidebar()
  useEffect(() => router.subscribe("onBeforeNavigate", () => setOpenMobile(false)), [router, setOpenMobile])
  return null
}
