import { Code, ConnectError } from "@connectrpc/connect"
import { BadRequestSchema, ErrorInfoSchema, LocalizedMessageSchema } from "@fidraq/proto/google/rpc/error_details_pb"
import { m } from "@/paraglide/messages"

export type Problem = {
  code: Code
  reason: string | undefined
  message: string
}

export function problemOf(err: unknown): Problem {
  if (!(err instanceof ConnectError)) {
    return { code: Code.Unknown, reason: undefined, message: m.error_generic() }
  }
  const [info] = err.findDetails(ErrorInfoSchema)
  const [localized] = err.findDetails(LocalizedMessageSchema)
  return {
    code: err.code,
    reason: info?.reason,
    message: localized?.message || fallbackMessage(err, info !== undefined),
  }
}

export function fieldProblems(err: unknown): Record<string, string> {
  if (!(err instanceof ConnectError)) return {}
  const out: Record<string, string> = {}
  for (const request of err.findDetails(BadRequestSchema)) {
    for (const v of request.fieldViolations) {
      if (!(v.field in out)) out[v.field] = v.localizedMessage?.message || v.description
    }
  }
  return out
}

export function isTemporary(err: unknown): boolean {
  if (!(err instanceof ConnectError)) return false
  return err.code === Code.Unavailable || err.code === Code.DeadlineExceeded || err.code === Code.Aborted || err.cause instanceof TypeError
}

export function isNotFound(err: unknown): boolean {
  return err instanceof ConnectError && err.code === Code.NotFound
}

function fallbackMessage(err: ConnectError, fromServer: boolean): string {
  if (!fromServer && (err.code === Code.Unavailable || err.cause instanceof TypeError)) {
    return m.error_unreachable()
  }
  switch (err.code) {
    case Code.PermissionDenied:
      return m.error_no_access()
    case Code.NotFound:
      return m.error_not_found()
    default:
      return m.error_generic()
  }
}
