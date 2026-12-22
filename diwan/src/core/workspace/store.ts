import { create } from "zustand"
import { persist } from "zustand/middleware"

interface WorkspaceState {
  lastAccountId: string | null
  actions: {
    remember: (accountId: string) => void
    clear: () => void
  }
}

export const useWorkspaceStore = create<WorkspaceState>()(
  persist(
    (set) => ({
      lastAccountId: null,
      actions: {
        remember: (accountId) => set({ lastAccountId: accountId }),
        clear: () => set({ lastAccountId: null }),
      },
    }),
    {
      name: "fidraq-workspace",
      partialize: (state) => ({ lastAccountId: state.lastAccountId }),
      merge: (persisted, current) => {
        const saved = typeof persisted === "object" && persisted !== null && "lastAccountId" in persisted ? persisted.lastAccountId : undefined
        return { ...current, lastAccountId: typeof saved === "string" ? saved : null }
      },
    },
  ),
)
