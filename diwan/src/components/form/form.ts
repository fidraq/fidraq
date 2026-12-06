import { createFormHook } from "@tanstack/react-form"
import { fieldContext, formContext } from "./context"
import { FormError, SubmitButton, TextField } from "./fields"

export const { useAppForm } = createFormHook({
  fieldContext,
  formContext,
  fieldComponents: { TextField },
  formComponents: { SubmitButton, FormError },
})
