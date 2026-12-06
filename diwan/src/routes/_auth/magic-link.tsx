import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { CircleNotch } from "@phosphor-icons/react"
import { completeAuth } from "@/gen/fidraq/dashboard/auth/v1/auth-AuthService_connectquery"
import { Button } from "@/components/ui/button"
import { useSessionStore } from "@/core/session/store"
import { problemOf } from "@/core/errors"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/_auth/magic-link")({
  validateSearch: (search: Record<string, unknown>): { token?: string } => ({
    token: typeof search.token === "string" ? search.token : undefined,
  }),
  component: MagicLink,
})

function MagicLink() {
  const { token } = Route.useSearch()
  const login = useSessionStore((s) => s.actions.login)
  const navigate = useNavigate()
  const complete = useMutation(completeAuth)

  if (!token || complete.isError) {
    return (
      <div className="space-y-4 text-center">
        <h1 className="text-2xl font-semibold tracking-tight">{m.magic_link_failed_title()}</h1>
        <p className="text-sm text-muted-foreground">{complete.isError ? problemOf(complete.error).message : m.magic_link_missing()}</p>
        <Button asChild variant="outline" className="w-full">
          <Link to="/sign-in">{m.magic_link_new()}</Link>
        </Button>
      </div>
    )
  }

  const signIn = () =>
    complete.mutate(
      { token },
      {
        onSuccess: (data) => {
          login(data.accessToken, data.refreshToken)
          void navigate({ to: "/" })
        },
      },
    )

  return (
    <div className="space-y-6 text-center">
      <div className="space-y-2">
        <h1 className="text-2xl font-semibold tracking-tight">{m.magic_link_title()}</h1>
        <p className="text-sm text-muted-foreground">{m.magic_link_body()}</p>
      </div>
      <Button className="w-full" onClick={signIn} disabled={complete.isPending}>
        {complete.isPending && <CircleNotch className="size-4 animate-spin" />}
        {m.magic_link_continue()}
      </Button>
    </div>
  )
}
