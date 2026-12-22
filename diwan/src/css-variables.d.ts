import "react"

declare module "react" {
  interface CSSProperties {
    "--frame"?: string
    "--sidebar-width"?: string
  }
}
