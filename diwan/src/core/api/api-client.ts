import { createConnectTransport } from "@connectrpc/connect-web"
import { QueryClient } from "@tanstack/react-query"
import { languageInterceptor } from "./language-interceptor"
import { sessionInterceptor } from "./session-interceptor"
import { isTemporary } from "../errors"
import { apiUrl } from "../config"

export const transport = createConnectTransport({
  baseUrl: apiUrl,
  interceptors: [languageInterceptor, sessionInterceptor],
})

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: true,
      retry: (failures, err) => failures < 2 && isTemporary(err),
      staleTime: 10_000,
    },
  },
})
