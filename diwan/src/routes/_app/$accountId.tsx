import { useEffect } from "react"
import { createFileRoute, notFound, Outlet, useRouter } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { useWorkspaceStore } from "@/core/workspace/store"
import type { CSSProperties } from "react"
import { SidebarInset, SidebarProvider, useSidebar } from "@/components/ui/sidebar"
import { Button } from "@/components/ui/button"
import { AppSidebar } from "@/components/app/AppSidebar"
import { AppHeader } from "@/components/app/AppHeader"
import { TestFrame } from "@/components/app/TestFrame"
import { useMode, useSwitchMode } from "@/core/mode"
import { m } from "@/paraglide/messages"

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
  const mode = useMode()
  const switchMode = useSwitchMode()
  const test = mode === "test"
  const frame: CSSProperties = { "--frame": test ? "var(--spacing-test-frame)" : "0px", "--sidebar-width": "15rem" }
  return (
    <SidebarProvider style={frame} className="bg-background pt-(--frame)">
      {test && (
        <div className="fixed inset-x-0 top-0 z-30">
          <TestFrame
            action={
              <Button size="sm" onClick={() => switchMode("live")}>
                {m.test_frame_switch()}
              </Button>
            }
          />
        </div>
      )}
      <CloseMenuOnNavigate />
      <AppSidebar workspace={workspace} account={account} className="top-(--frame) h-[calc(100svh-var(--frame))]" />
      <SidebarInset className="min-w-0">
        <AppHeader title={account.displayName} />
        <div className="flex-1 px-5 pb-10 lg:px-10">
          <Outlet />
        </div>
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
