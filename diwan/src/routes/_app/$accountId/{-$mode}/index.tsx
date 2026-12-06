import { createFileRoute } from "@tanstack/react-router"
import { PageHeader } from "@/components/app/states"
import { m } from "@/paraglide/messages"

export const Route = createFileRoute("/_app/$accountId/{-$mode}/")({
  component: Home,
})

function Home() {
  return <PageHeader title={m.nav_home()} />
}
