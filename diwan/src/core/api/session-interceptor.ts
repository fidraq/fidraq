import type { Interceptor } from "@connectrpc/connect"
import { AuthService } from "@fidraq/proto/fidraq/dashboard/auth/v1/auth_pb"
import { isSignedOut, sessionEnded, sessionKnown } from "../session/session"

export const sessionInterceptor: Interceptor = (next) => async (req) => {
  try {
    return await next(req)
  } catch (err) {
    if (isSignedOut(err) && req.service.typeName !== AuthService.typeName && sessionKnown()) sessionEnded()
    throw err
  }
}
