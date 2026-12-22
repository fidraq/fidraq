import { CircleNotch } from "@phosphor-icons/react"
import { useStore } from "@tanstack/react-form"
import type { ComponentProps, ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

import { useFieldContext, useFormContext } from "./context"

export function TextField({ label, hint, id, ...input }: { label: string; hint?: string } & Omit<ComponentProps<typeof Input>, "value" | "onChange" | "onBlur" | "name">) {
  const field = useFieldContext<string>()
  const inputId = id ?? field.name
  const attempted = useStore(field.form.store, (s) => s.submissionAttempts > 0)
  const shown = field.state.meta.isBlurred || attempted
  const errors = shown ? field.state.meta.errors.filter((e): e is string => typeof e === "string") : []
  return (
    <div className="grid gap-2">
      <Label htmlFor={inputId}>{label}</Label>
      <Input
        {...input}
        id={inputId}
        name={field.name}
        value={field.state.value}
        onChange={(e) => field.handleChange(e.target.value)}
        onBlur={field.handleBlur}
        aria-invalid={errors.length > 0}
        aria-describedby={errors.length > 0 ? `${inputId}-error` : undefined}
      />
      {errors.length > 0 ? (
        <p id={`${inputId}-error`} className="text-sm text-destructive">
          {errors[0]}
        </p>
      ) : (
        hint && <p className="text-sm text-muted-foreground">{hint}</p>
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
