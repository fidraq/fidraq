import { createFileRoute } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { initiateAuth } from "@/gen/fidraq/dashboard/auth/v1/auth-AuthService_connectquery"
import { useAppForm } from "@/components/form/form"
import { problemOf } from "@/core/errors"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/_auth/sign-in")({
  component: SignIn,
})

const email = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

function SignIn() {
  const send = useMutation(initiateAuth)
  const form = useAppForm({
    defaultValues: { email: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        try {
          await send.mutateAsync({ email: value.email.trim() })
          return undefined
        } catch (err) {
          return problemOf(err).message
        }
      },
    },
  })

  if (send.isSuccess) {
    return (
      <div className="space-y-2 text-center">
        <h1 className="text-2xl font-semibold tracking-tight">{m.sign_in_sent_title()}</h1>
        <p className="text-sm text-muted-foreground">{m.sign_in_sent_body({ email: send.variables?.email ?? "" })}</p>
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <div className="space-y-2 text-center">
        <h1 className="text-2xl font-semibold tracking-tight">{m.sign_in_title()}</h1>
        <p className="text-sm text-muted-foreground">{m.sign_in_subtitle()}</p>
      </div>
      <form
        className="space-y-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        <form.AppField
          name="email"
          validators={{ onChange: ({ value }) => (email.test(value.trim()) ? undefined : m.sign_in_email_invalid()) }}
        >
          {(field) => <field.TextField label={m.sign_in_email_label()} type="email" autoComplete="email" placeholder={m.sign_in_email_placeholder()} autoFocus />}
        </form.AppField>
        <form.AppForm>
          <form.FormError />
          <form.SubmitButton pending={m.sign_in_sending()}>{m.sign_in_continue()}</form.SubmitButton>
        </form.AppForm>
      </form>
    </div>
  )
}
