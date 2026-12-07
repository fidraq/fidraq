import { CircleNotch } from "@phosphor-icons/react"
import { useStore } from "@tanstack/react-form"
import type { ComponentProps, ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

import { useFieldContext, useFormContext } from "./context"

export function TextField({ label, ...input }: { label: string } & Omit<ComponentProps<typeof Input>, "value" | "onChange" | "onBlur" | "name" | "id">) {
  const field = useFieldContext<string>()
  const attempted = useStore(field.form.store, (s) => s.submissionAttempts > 0)
  const shown = field.state.meta.isBlurred || attempted
  const errors = shown ? field.state.meta.errors.filter((e): e is string => typeof e === "string") : []
  return (
    <div className="grid gap-2">
      <Label htmlFor={field.name}>{label}</Label>
      <Input
        {...input}
        id={field.name}
        name={field.name}
        value={field.state.value}
        onChange={(e) => field.handleChange(e.target.value)}
        onBlur={field.handleBlur}
        aria-invalid={errors.length > 0}
        aria-describedby={errors.length > 0 ? `${field.name}-error` : undefined}
      />
      {errors.length > 0 && (
        <p id={`${field.name}-error`} className="text-sm text-destructive">
          {errors[0]}
        </p>
      )}
    </div>
  )
}

export function SubmitButton({ children, pending, size }: { children: ReactNode; pending: ReactNode; size?: ComponentProps<typeof Button>["size"] }) {
  const form = useFormContext()
  return (
    <form.Subscribe selector={(s) => s.isSubmitting}>
      {(submitting) => (
        <Button type="submit" size={size} className="w-full" disabled={submitting}>
          {submitting ? (
            <>
              <CircleNotch className="size-4 animate-spin" />
              {pending}
            </>
          ) : (
            children
          )}
        </Button>
      )}
    </form.Subscribe>
  )
}

export function FormError() {
  const form = useFormContext()
  return (
    <form.Subscribe selector={(s) => s.errorMap.onSubmit}>
      {(error) =>
        typeof error === "string" ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null
      }
    </form.Subscribe>
  )
}
