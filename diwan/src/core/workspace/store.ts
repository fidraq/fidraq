import { create } from 'zustand'
import { persist } from 'zustand/middleware'

interface WorkspaceState {
  lastActiveProjectId: string | null
  actions: {
    setLastActiveProject: (id: string) => void
    clear: () => void
  }
}

export const useWorkspaceStore = create<WorkspaceState>()(
  persist(
    (set) => ({
      lastActiveProjectId: null,
      actions: {
        setLastActiveProject: (id) => set({ lastActiveProjectId: id }),
        clear: () => set({ lastActiveProjectId: null }),
      },
    }),
    {
      name: 'fidraq-workspace-context',
      partialize: (state) => ({ lastActiveProjectId: state.lastActiveProjectId }),
      merge: (persisted, current) => {
        const saved =
          typeof persisted === 'object' && persisted !== null && 'lastActiveProjectId' in persisted
            ? persisted.lastActiveProjectId
            : undefined
        return {
          ...current,
          lastActiveProjectId: typeof saved === 'string' ? saved : current.lastActiveProjectId,
        }
      },
    }
  )
)
