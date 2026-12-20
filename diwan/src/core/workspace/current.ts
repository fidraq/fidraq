import { useSuspenseQuery } from "@tanstack/react-query"
import { notFound, useParams } from "@tanstack/react-router"
import { workspaceQuery } from "@/core/api/queries"
import { Organization_Role, type Organization } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb"

export function useCurrentAccount() {
  const { accountId } = useParams({ from: "/_app/$accountId" })
  const { data: workspace } = useSuspenseQuery(workspaceQuery())
  const organization = workspace.organizations.find((o) => o.accounts.some((a) => a.id === accountId))
  const account = organization?.accounts.find((a) => a.id === accountId)
  if (!organization || !account) throw notFound()
  return { workspace, organization, account }
}

export function canManage(organization: Organization | undefined): boolean {
  return organization?.role === Organization_Role.OWNER || organization?.role === Organization_Role.ADMIN
}
