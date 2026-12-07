import { createConnectTransport, type ConnectTransportOptions } from "@connectrpc/connect-web"
import { QueryClient } from "@tanstack/react-query";
import { authInterceptor } from "./auth-interceptor";
import { languageInterceptor } from "./language-interceptor";
import { isTemporary } from "../errors";
import { createClient } from "@connectrpc/connect";
import { AuthService } from "../../gen/fidraq/dashboard/auth/v1/auth_pb";

import { apiUrl } from "../config";

const baseTransportOpts: ConnectTransportOptions = {
  baseUrl: apiUrl,
  interceptors: [languageInterceptor],
};

const nakedTransport = createConnectTransport(baseTransportOpts)
export const refreshClient = createClient(AuthService, nakedTransport);

export const transport = createConnectTransport({
  ...baseTransportOpts,
  interceptors: [languageInterceptor, authInterceptor],
});

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      refetchOnWindowFocus: true,
      retry: (failures, err) => failures < 2 && isTemporary(err),
      staleTime: 10_000
    },
  },
});
