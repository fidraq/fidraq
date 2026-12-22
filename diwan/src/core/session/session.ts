import { Code, ConnectError } from "@connectrpc/connect"
import { queryClient } from "../api/api-client"
import { useWorkspaceStore } from "../workspace/store"

const channel = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel("fidraq-session")

export function isSignedOut(err: unknown) {
  return err instanceof ConnectError && err.code === Code.Unauthenticated
}

export function sessionKnown() {
  return queryClient
    .getQueryCache()
    .getAll()
    .some((query) => query.state.status === "success")
}

export function onSignInPage() {
  return window.location.pathname.startsWith("/sign-in")
}

export function sessionEnded() {
  useWorkspaceStore.getState().actions.clear()
  if (onSignInPage()) {
    queryClient.clear()
    return
  }
  window.location.assign("/sign-in")
}

export function signedOut() {
  channel?.postMessage("signed-out")
  sessionEnded()
}

export function signedIn() {
  queryClient.clear()
  channel?.postMessage("signed-in")
}

channel?.addEventListener("message", (event) => {
  if (event.data === "signed-out") sessionEnded()
  if (event.data === "signed-in" && onSignInPage()) window.location.assign("/")
})
