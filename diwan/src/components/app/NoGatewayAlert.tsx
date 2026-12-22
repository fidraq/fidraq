import { Link } from "@tanstack/react-router"
import { WarningCircle } from "@phosphor-icons/react"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { m } from "@/paraglide/messages"

export function NoGatewayAlert({ accountId, segment }: { accountId: string; segment: string | undefined }) {
  return (
    <Alert>
      <WarningCircle />
      <AlertTitle>{m.link_no_gateway_title()}</AlertTitle>
      <AlertDescription>
        <span>
          {m.link_no_gateway_body()}{" "}
          <Link to="/$accountId/{-$mode}/settings/gateways" params={{ accountId, mode: segment }} className="font-medium text-primary hover:underline">
            {m.setup_connect_gateway_action()}
          </Link>
        </span>
      </AlertDescription>
    </Alert>
  )
}
