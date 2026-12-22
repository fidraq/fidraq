import { useRef, useState } from "react"
import { createFileRoute, redirect, useNavigate } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { useQueryClient, useSuspenseQuery } from "@tanstack/react-query"
import { createOrganization, updateUser } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace-WorkspaceService_connectquery"
import { AuthFrame } from "@/components/app/AuthFrame"
import { Skeletonize } from "@/components/app/Skeletonize"
import { useAppForm } from "@/components/form/form"
import { workspaceQuery } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { segmentOf } from "@/core/mode"
import { isSignedOut } from "@/core/session/session"
import { useWorkspaceStore } from "@/core/workspace/store"
import { maxName, nameProblem } from "@/lib/names"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/welcome")({
  beforeLoad: async ({ context }) => {
    const workspace = await context.queryClient.ensureQueryData(workspaceQuery()).catch((err: unknown) => {
      if (isSignedOut(err)) throw redirect({ to: "/sign-in" })
      throw err
    })
    if (workspace.organizations.length > 0) throw redirect({ to: "/", replace: true })
  },
  component: Welcome,
  pendingComponent: WelcomePending,
  pendingMs: 0,
  pendingMinMs: 0,
})

function Welcome() {
  const { data: workspace } = useSuspenseQuery(workspaceQuery())
  const [askName] = useState(() => !workspace.user?.displayName)
  return (
    <AuthFrame>
      <WelcomeForm askName={askName} knownName={workspace.user?.displayName ?? ""} />
    </AuthFrame>
  )
}

function WelcomePending() {
  return (
    <AuthFrame>
      <Skeletonize loading>
        <WelcomeForm askName knownName="" />
      </Skeletonize>
    </AuthFrame>
  )
}

function WelcomeForm({ askName, knownName }: { askName: boolean; knownName: string }) {
  const keys = useRef(new Map<string, string>())
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const saveName = useMutation(updateUser)
  const create = useMutation(createOrganization)

  const form = useAppForm({
    defaultValues: { name: "", business: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          const name = askName ? value.name.trim() : knownName
          if (askName) await saveName.mutateAsync({ user: { displayName: name } })
          const request = { displayName: organizationName(name), accountDisplayName: value.business.trim() }
          const sent = JSON.stringify(request)
          const idempotencyKey = keys.current.get(sent) ?? crypto.randomUUID()
          keys.current.set(sent, idempotencyKey)
          const organization = await create.mutateAsync({ ...request, idempotencyKey })
          const account = organization.accounts[0]
          await queryClient.invalidateQueries({ queryKey: workspaceQuery().queryKey })
          if (account) {
            useWorkspaceStore.getState().actions.remember(account.id)
            await navigate({ to: "/$accountId/{-$mode}", params: { accountId: account.id, mode: segmentOf("test") }, replace: true })
          } else {
            await navigate({ to: "/", replace: true })
          }
          return undefined
        } catch (err) {
          const workspace = await queryClient.fetchQuery({ ...workspaceQuery(), staleTime: 0 }).catch(() => undefined)
          if (workspace && workspace.organizations.length > 0) {
            await navigate({ to: "/", replace: true })
            return undefined
          }
          return problemOf(err).message
        }
      },
    },
  })

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-2">
        <h1 className="text-title">{m.welcome_title()}</h1>
        <p className="text-base text-muted-foreground">{askName ? m.welcome_subtitle() : m.welcome_subtitle_business()}</p>
      </div>
      <form
        className="flex flex-col gap-5"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        {askName && (
          <form.AppField name="name" validators={{ onChange: ({ value }) => nameProblem(value, m.welcome_name_required) }}>
            {(field) => <field.TextField label={m.welcome_name_label()} autoComplete="name" autoFocus maxLength={maxName * 2} className="h-10 px-3 text-base md:text-base" />}
          </form.AppField>
        )}
        <form.AppField name="business" validators={{ onChange: ({ value }) => nameProblem(value, m.welcome_business_required) }}>
          {(field) => (
            <field.TextField
              label={m.welcome_business_label()}
              hint={m.welcome_business_hint()}
              autoComplete="organization"
              autoFocus={!askName}
              maxLength={maxName * 2}
              className="h-10 px-3 text-base md:text-base"
            />
          )}
        </form.AppField>
        <form.AppForm>
          <div className="min-h-5">
            <form.FormError />
          </div>
          <form.SubmitButton size="lg" pending={m.welcome_creating()}>
            {m.welcome_create()}
          </form.SubmitButton>
        </form.AppForm>
      </form>
    </div>
  )
}

function organizationName(name: string) {
  const room = maxName - Array.from(m.welcome_organization_default({ name: "" })).length
  return m.welcome_organization_default({ name: Array.from(name).slice(0, room).join("").trim() })
}
