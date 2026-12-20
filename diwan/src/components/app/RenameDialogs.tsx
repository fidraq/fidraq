import { useMutation } from "@connectrpc/connect-query"
import { useQueryClient } from "@tanstack/react-query"
import { updateAccount, updateOrganization } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace-WorkspaceService_connectquery"
import type { Account, Organization } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace_pb"
import { useAppForm } from "@/components/form/form"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { workspaceQuery } from "@/core/api/queries"
import { problemOf } from "@/core/errors"
import { maxName, nameProblem } from "@/lib/names"
import { m } from "@/paraglide/messages"
import { toast } from "sonner"

type Copy = { title: string; body: string; label: string; required: () => string; done: string; autoComplete: string }

type DialogProps = { open: boolean; onOpenChange: (open: boolean) => void }

export function RenameAccountDialog({ account, ...props }: DialogProps & { account: Account }) {
  const rename = useMutation(updateAccount)
  return (
    <RenameDialog
      {...props}
      current={account.displayName}
      save={(name) => rename.mutateAsync({ accountId: account.id, account: { displayName: name }, updateMask: { paths: ["display_name"] } })}
      copy={{ title: m.account_rename_title(), body: m.account_rename_body(), label: m.welcome_business_label(), required: m.welcome_business_required, done: m.account_renamed(), autoComplete: "organization" }}
    />
  )
}

export function RenameOrganizationDialog({ organization, ...props }: DialogProps & { organization: Organization }) {
  const rename = useMutation(updateOrganization)
  return (
    <RenameDialog
      {...props}
      current={organization.displayName}
      save={(name) => rename.mutateAsync({ organizationId: organization.id, organization: { displayName: name }, updateMask: { paths: ["display_name"] } })}
      copy={{ title: m.organization_rename_title(), body: m.organization_rename_body(), label: m.organization_name_label(), required: m.organization_name_required, done: m.organization_renamed(), autoComplete: "off" }}
    />
  )
}

function RenameDialog({ open, onOpenChange, ...form }: DialogProps & FormProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">{open && <RenameForm {...form} onDone={() => onOpenChange(false)} />}</DialogContent>
    </Dialog>
  )
}

type FormProps = { current: string; save: (name: string) => Promise<unknown>; copy: Copy }

function RenameForm({ current, save, copy, onDone }: FormProps & { onDone: () => void }) {
  const queryClient = useQueryClient()
  const form = useAppForm({
    defaultValues: { name: current },
    validators: {
      onSubmitAsync: async ({ value }) => {
        const name = value.name.trim()
        if (name === current) {
          onDone()
          return undefined
        }
        try {
          await save(name)
          await queryClient.invalidateQueries({ queryKey: workspaceQuery().queryKey })
          toast.success(copy.done)
          onDone()
          return undefined
        } catch (err) {
          return problemOf(err).message
        }
      },
    },
  })
  return (
    <form
      className="flex flex-col gap-5"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void form.handleSubmit()
      }}
    >
      <DialogHeader>
        <DialogTitle>{copy.title}</DialogTitle>
        <DialogDescription>{copy.body}</DialogDescription>
      </DialogHeader>
      <form.AppField name="name" validators={{ onChange: ({ value }) => nameProblem(value, copy.required) }}>
        {(field) => <field.TextField label={copy.label} autoComplete={copy.autoComplete} autoFocus maxLength={maxName * 2} />}
      </form.AppField>
      <form.AppForm>
        <div className="min-h-5">
          <form.FormError />
        </div>
      </form.AppForm>
      <DialogFooter>
        <Button type="button" variant="ghost" onClick={onDone}>
          {m.common_cancel()}
        </Button>
        <form.Subscribe selector={(s) => s.isSubmitting}>
          {(submitting) => (
            <Button type="submit" disabled={submitting}>
              {submitting ? m.common_saving() : m.common_save()}
            </Button>
          )}
        </form.Subscribe>
      </DialogFooter>
    </form>
  )
}
