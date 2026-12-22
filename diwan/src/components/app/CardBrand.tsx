import { CreditCard } from "@phosphor-icons/react"
import { cn } from "cn"
import amex from "@/assets/cards/amex.svg"
import diners from "@/assets/cards/diners.svg"
import discover from "@/assets/cards/discover.svg"
import jcb from "@/assets/cards/jcb.svg"
import mada from "@/assets/cards/mada.svg"
import maestro from "@/assets/cards/maestro.svg"
import mastercard from "@/assets/cards/mastercard.svg"
import unionpay from "@/assets/cards/unionpay.svg"
import visa from "@/assets/cards/visa.svg"
import { brandName } from "@/lib/payments"

const marks: Record<string, string> = {
  visa,
  mastercard,
  amex,
  american_express: amex,
  jcb,
  diners,
  diners_club: diners,
  discover,
  unionpay,
  china_unionpay: unionpay,
  mada,
  maestro,
}

export function CardBrand({ brand, className }: { brand: string; className?: string }) {
  const mark = marks[brand.trim().toLowerCase().replaceAll(" ", "_")]
  if (!mark)
    return (
      <span title={brandName(brand)} className={cn("inline-flex h-4 w-[1.6rem] shrink-0 items-center justify-center rounded-[3px] border bg-muted", className)}>
        <CreditCard className="size-3 text-muted-foreground" />
      </span>
    )
  return <img src={mark} alt="" title={brandName(brand)} width={38} height={24} className={cn("h-4 w-auto shrink-0", className)} />
}
