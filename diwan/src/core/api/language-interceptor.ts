import type { Interceptor } from "@connectrpc/connect"
import { getLocale } from "@/paraglide/runtime"

export const languageInterceptor: Interceptor = (next) => async (req) => {
  req.header.set("Accept-Language", getLocale())
  return next(req)
}
