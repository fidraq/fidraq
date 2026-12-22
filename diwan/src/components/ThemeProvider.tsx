import { useEffect, type ReactNode } from "react"
import { useTheme } from "@/core/theme"

export function ThemeProvider({ children }: { children: ReactNode }) {
  const { resolvedTheme } = useTheme()

  useEffect(() => {
    document.documentElement.classList.toggle("dark", resolvedTheme === "dark")
  }, [resolvedTheme])

  return children
}
