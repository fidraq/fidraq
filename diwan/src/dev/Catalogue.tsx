import { useState, type ReactNode } from "react"
import { CaretDown, Copy, CreditCard, Export, Info, LinkSimple, Plus, ReceiptX } from "@phosphor-icons/react"
import { toast } from "sonner"
import { PaymentIntent_State } from "@fidraq/proto/fidraq/payments/v1/types_pb"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { Checkbox } from "@/components/ui/checkbox"
import { Switch } from "@/components/ui/switch"
import { Label } from "@/components/ui/label"
import { Kbd } from "@/components/ui/kbd"
import { Spinner } from "@/components/ui/spinner"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { InputGroup, InputGroupAddon, InputGroupInput, InputGroupText } from "@/components/ui/input-group"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger, DialogClose } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuShortcut, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty"
import { TestFrame } from "@/components/app/TestFrame"
import { Skeletonize } from "@/components/app/Skeletonize"
import { StatusBadge } from "@/components/app/StatusBadge"
import { IntentState } from "@/components/app/IntentState"
import { SetupGuideView } from "@/components/app/SetupGuide"
import { EditorLayout, PreviewPanel } from "@/components/app/Editor"
import { UnsavedChangesDialog } from "@/components/app/UnsavedChangesDialog"
import { useLanguage } from "@/components/LanguageProvider"
import { ThemePicker } from "@/components/app/ThemePicker"
import { formatMoney, intlLocale } from "@/lib/format"
import { m } from "@/paraglide/messages"


export default function Catalogue() {
  const { locale, changeLanguage } = useLanguage()
  const [loading, setLoading] = useState(true)

  return (
    <div className="min-h-svh bg-background">
      <TestFrame action={<Button size="sm">{m.test_frame_switch()}</Button>} />
      <div className="mx-auto flex max-w-6xl flex-col gap-12 px-5 py-10 md:px-10">
        <header className="flex flex-col gap-4">
          <h1 className="text-title">{m.catalogue_title()}</h1>
          <p className="max-w-prose text-muted-foreground">{m.catalogue_body()}</p>
          <div className="flex flex-wrap items-center gap-3">
            <ThemePicker />
            <Button variant="outline" size="sm" onClick={() => changeLanguage(locale === "ar" ? "en" : "ar")}>
              {m.language_switch()}
            </Button>
          </div>
        </header>

        <Section title={m.catalogue_type()}>
          <div className="flex flex-col gap-3">
            <p className="text-hero">{m.catalogue_title_sample()}</p>
            <p className="text-title">{m.catalogue_title_sample()}</p>
            <p className="text-section">{m.catalogue_section_sample()}</p>
            <p className="text-card-title">{m.catalogue_card_sample()}</p>
            <p className="text-amount">{formatMoney("1250.500", "BHD")}</p>
            <p>{m.catalogue_body_sample()}</p>
            <p className="text-muted-foreground">{m.catalogue_body_sample()}</p>
            <p className="text-xs text-muted-foreground">{m.link_description_hint()}</p>
          </div>
        </Section>

        <Section title={m.catalogue_colours()}>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-6">
            {["background", "foreground", "primary", "muted", "muted-foreground", "border", "border-subtle", "success", "warning", "danger", "info", "neutral", "test-frame"].map((name) => (
              <div key={name} className="flex flex-col gap-1.5">
                <span className="h-12 rounded-lg ring-1 ring-border-subtle" style={{ background: `var(--${name})` }} />
                <code className="font-mono text-xs text-muted-foreground" dir="ltr">--{name}</code>
              </div>
            ))}
          </div>
        </Section>

        <Section title={m.catalogue_buttons()}>
          <div className="flex flex-col gap-4">
            <Row>
              <Button>{m.catalogue_primary()}</Button>
              <Button variant="outline">{m.catalogue_secondary()}</Button>
              <Button variant="ghost">{m.catalogue_ghost()}</Button>
              <Button variant="destructive">{m.catalogue_danger()}</Button>
              <Button disabled>{m.catalogue_disabled()}</Button>
              <Button disabled>
                <Spinner />
                {m.common_loading()}
              </Button>
            </Row>
            <Row>
              <Button variant="outline" size="icon" aria-label={m.catalogue_menu_open()}>
                <Export />
              </Button>
              <Button variant="outline">
                <Plus data-icon="inline-start" />
                {m.link_create_submit()}
              </Button>
              <Button size="lg">{m.common_continue()}</Button>
              <Button size="sm" variant="outline">{m.common_skip()}</Button>
            </Row>
          </div>
        </Section>

        <Section title={m.catalogue_fields()}>
          <FieldGroup className="max-w-md">
            <Field>
              <FieldLabel htmlFor="c-amount">{m.payments_amount()}</FieldLabel>
              <InputGroup>
                <InputGroupAddon>
                  <InputGroupText>BHD</InputGroupText>
                </InputGroupAddon>
                <InputGroupInput id="c-amount" inputMode="decimal" placeholder="0.000" dir="ltr" />
              </InputGroup>
            </Field>
            <Field data-invalid>
              <FieldLabel htmlFor="c-bad">{m.payments_amount()}</FieldLabel>
              <Input id="c-bad" aria-invalid defaultValue="0" dir="ltr" />
              <FieldError>{m.link_amount_invalid()}</FieldError>
            </Field>
            <Field>
              <FieldLabel htmlFor="c-desc">{m.payments_description()}</FieldLabel>
              <FieldDescription>{m.link_description_hint()}</FieldDescription>
              <Textarea id="c-desc" />
            </Field>
            <Field>
              <FieldLabel>{m.link_currency()}</FieldLabel>
              <Select defaultValue="BHD">
                <SelectTrigger className="w-40">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="BHD">BHD</SelectItem>
                  <SelectItem value="SAR">SAR</SelectItem>
                  <SelectItem value="USD">USD</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field orientation="horizontal">
              <Checkbox id="c-check" defaultChecked />
              <Label htmlFor="c-check">{m.link_expiry()}</Label>
            </Field>
            <Field orientation="horizontal">
              <Switch id="c-switch" defaultChecked />
              <Label htmlFor="c-switch">{m.test_mode()}</Label>
            </Field>
          </FieldGroup>
        </Section>

        <Section title={m.catalogue_badges()}>
          <Row>
            {[PaymentIntent_State.SUCCEEDED, PaymentIntent_State.PROCESSING, PaymentIntent_State.REQUIRES_ACTION, PaymentIntent_State.REQUIRES_PAYMENT_METHOD, PaymentIntent_State.CANCELED].map((s) => (
              <IntentState key={s} state={s} />
            ))}
            <StatusBadge tone="danger">{m.payment_status_failed()}</StatusBadge>
            <StatusBadge tone="neutral">{m.payment_status_refunded()}</StatusBadge>
            <StatusBadge tone="neutral">{m.payment_status_partially_refunded()}</StatusBadge>
          </Row>
        </Section>

        <Section title={m.catalogue_menus()}>
          <Row>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline">
                  <Plus data-icon="inline-start" />
                  {m.catalogue_menu_open()}
                  <CaretDown data-icon="inline-end" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-72">
                <DropdownMenuItem>
                  <LinkSimple />
                  {m.setup_create_link()}
                  <DropdownMenuShortcut className="flex gap-1">
                    <Kbd>c</Kbd>
                    <Kbd>l</Kbd>
                  </DropdownMenuShortcut>
                </DropdownMenuItem>
                <DropdownMenuItem>
                  <CreditCard />
                  {m.setup_test_payment()}
                  <DropdownMenuShortcut className="flex gap-1">
                    <Kbd>c</Kbd>
                    <Kbd>p</Kbd>
                  </DropdownMenuShortcut>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <Button variant="outline" onClick={() => toast.success(m.catalogue_toast_done())}>
              <Copy data-icon="inline-start" />
              {m.catalogue_toast()}
            </Button>
          </Row>
        </Section>

        <Section title={m.catalogue_dialogs()}>
          <Row>
            <RefundDialogPreview />
            <UnsavedPreview />
          </Row>
        </Section>

        <Section title={m.catalogue_navigation()}>
          <Tabs defaultValue="payments">
            <TabsList variant="line">
              <TabsTrigger value="payments">{m.nav_payments()}</TabsTrigger>
              <TabsTrigger value="links">{m.nav_links()}</TabsTrigger>
              <TabsTrigger value="gateways">{m.nav_gateways()}</TabsTrigger>
            </TabsList>
            <TabsContent value="payments" className="pt-4 text-muted-foreground">{m.catalogue_body_sample()}</TabsContent>
            <TabsContent value="links" className="pt-4 text-muted-foreground">{m.links_empty_body()}</TabsContent>
            <TabsContent value="gateways" className="pt-4 text-muted-foreground">{m.gateways_empty_body()}</TabsContent>
          </Tabs>
        </Section>

        <Section title={m.catalogue_table()}>
          <div className="flex items-center gap-2">
            <Switch id="catalogue-loading" checked={loading} onCheckedChange={setLoading} />
            <Label htmlFor="catalogue-loading">{m.catalogue_loading()}</Label>
          </div>
          <Skeletonize loading={loading}>
            <div className="flex flex-wrap items-center gap-3">
              <Button>
                <Plus weight="bold" />
                {m.payment_new_title()}
              </Button>
              <Button variant="outline">{m.common_next()}</Button>
              <IntentState state={PaymentIntent_State.SUCCEEDED} />
            </div>
            <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{m.payments_amount()}</TableHead>
                <TableHead>{m.payments_status()}</TableHead>
                <TableHead>{m.payments_description()}</TableHead>
                <TableHead>{m.catalogue_customer()}</TableHead>
                <TableHead>{m.payments_date()}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {samples.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className="font-semibold tabular-nums">{formatMoney(row.amount, row.currency)}</TableCell>
                  <TableCell>
                    <IntentState state={row.state} />
                  </TableCell>
                  <TableCell>{row.description}</TableCell>
                  <TableCell className="text-muted-foreground" dir="ltr">{row.email}</TableCell>
                  <TableCell className="text-muted-foreground">{new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: "medium", timeStyle: "short" }).format(row.at)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
            </Table>
          </Skeletonize>
        </Section>

        <Section title={m.catalogue_surfaces()}>
          <div className="flex flex-col gap-6">
            <Alert className="border-0 bg-muted">
              <Info />
              <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                <span>{m.catalogue_info()}</span>
                <Button variant="link" className="h-auto p-0">{m.catalogue_info_action()}</Button>
              </AlertDescription>
            </Alert>
            <div className="grid gap-2 rounded-2xl bg-muted p-2 sm:grid-cols-2">
              <div className="rounded-xl bg-background p-6">
                <p className="text-sm font-medium">{m.catalogue_balance()}</p>
                <p className="text-amount mt-1 tabular-nums">{formatMoney("1250.500", "BHD")}</p>
              </div>
              <div className="rounded-xl bg-background p-6">
                <p className="text-sm font-medium">{m.nav_payments()}</p>
                <p className="text-amount mt-1 tabular-nums">12</p>
              </div>
            </div>
            <div className="grid items-start gap-6 lg:grid-cols-2">
              <Empty className="bg-muted">
                <EmptyHeader>
                  <EmptyTitle className="text-section">{m.links_empty_title()}</EmptyTitle>
                  <EmptyDescription>{m.links_empty_body()}</EmptyDescription>
                </EmptyHeader>
                <EmptyContent>
                  <Button>{m.link_create_submit()}</Button>
                </EmptyContent>
              </Empty>
              <SetupGuideView
                accountId="acct_0000000000000000000000"
                steps={[
                  { id: "gateway", title: m.setup_connect_gateway(), body: m.setup_connect_gateway_body(), action: m.setup_connect_gateway_action(), to: "/$accountId/{-$mode}/settings/gateways", live: false, done: true },
                  { id: "payment", title: m.setup_test_payment(), body: m.setup_test_payment_body(), action: m.setup_test_payment_action(), to: "/$accountId/{-$mode}/payments", live: false, done: false },
                  { id: "link", title: m.setup_create_link(), body: m.setup_create_link_body(), action: m.setup_create_link_action(), to: "/$accountId/{-$mode}/links/new", live: false, done: false },
                  { id: "live", title: m.setup_live_gateway(), body: m.setup_go_live_body(), action: m.setup_go_live_action(), to: "/$accountId/{-$mode}/settings/gateways", live: true, done: false },
                ]}
              />
            </div>
          </div>
        </Section>

        <Section title={m.catalogue_editor()}>
          <div className="flex h-[44rem] overflow-hidden rounded-2xl ring-1 ring-border-subtle">
            <EditorLayout
              title={m.link_create_title()}
              onClose={() => undefined}
              action={<Button>{m.link_create_submit()}</Button>}
              form={
                <FieldGroup>
                  <Field>
                    <FieldLabel htmlFor="e-amount">{m.payments_amount()}</FieldLabel>
                    <InputGroup>
                      <InputGroupAddon>
                        <InputGroupText>BHD</InputGroupText>
                      </InputGroupAddon>
                      <InputGroupInput id="e-amount" inputMode="decimal" placeholder="0.000" dir="ltr" />
                    </InputGroup>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="e-desc">{m.payments_description()}</FieldLabel>
                    <FieldDescription>{m.link_description_hint()}</FieldDescription>
                    <Textarea id="e-desc" />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="e-exp">{m.link_expiry()}</FieldLabel>
                    <FieldDescription>{m.link_expiry_hint()}</FieldDescription>
                    <Input id="e-exp" type="date" className="w-44" />
                  </Field>
                </FieldGroup>
              }
              preview={<PreviewPanel host="checkout.fidraq.com">{() => <CheckoutPlaceholder />}</PreviewPanel>}
            />
          </div>
        </Section>
      </div>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-5">
      <h2 className="border-b pb-3 text-section">{title}</h2>
      {children}
    </section>
  )
}

function Row({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-center gap-3">{children}</div>
}

function RefundDialogPreview() {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline">
          <ReceiptX data-icon="inline-start" />
          {m.refund_title()}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{m.refund_title()}</DialogTitle>
          <DialogDescription>{m.refund_body()}</DialogDescription>
        </DialogHeader>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="r-amount">{m.refund_amount()}</FieldLabel>
            <InputGroup>
              <InputGroupAddon>
                <InputGroupText>BHD</InputGroupText>
              </InputGroupAddon>
              <InputGroupInput id="r-amount" defaultValue="25.000" dir="ltr" />
            </InputGroup>
            <FieldDescription>{m.refund_amount_hint({ amount: formatMoney("25.000", "BHD") })}</FieldDescription>
          </Field>
          <Field>
            <FieldLabel>{m.refund_reason()}</FieldLabel>
            <Select defaultValue="requested">
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="requested">{m.refund_reason_requested()}</SelectItem>
                <SelectItem value="duplicate">{m.refund_reason_duplicate()}</SelectItem>
                <SelectItem value="fraud">{m.refund_reason_fraud()}</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        </FieldGroup>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline">{m.common_cancel()}</Button>
          </DialogClose>
          <Button>{m.refund_submit()}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function UnsavedPreview() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}>
        {m.unsaved_title()}
      </Button>
      <UnsavedChangesDialog open={open} onStay={() => setOpen(false)} onLeave={() => setOpen(false)} />
    </>
  )
}

function CheckoutPlaceholder() {
  return (
    <div className="grid size-full grid-cols-2 bg-background">
      <div className="flex flex-col gap-4 p-16">
        <span className="h-6 w-24 rounded bg-muted" />
        <span className="mt-8 h-5 w-40 rounded bg-muted" />
        <span className="h-12 w-56 rounded bg-muted" />
      </div>
      <div className="flex flex-col gap-4 border-s p-16">
        <span className="h-6 w-32 rounded bg-muted" />
        <span className="h-11 rounded-lg bg-muted" />
        <span className="h-40 rounded-lg bg-muted" />
        <span className="h-12 rounded-lg bg-primary" />
      </div>
    </div>
  )
}

const samples = [
  { id: "1", amount: "25.000", currency: "BHD", state: PaymentIntent_State.SUCCEEDED, description: "Annual plan", email: "abualbaqa.alrundi@example.com", at: new Date(2026, 11, 7, 9, 41) },
  { id: "2", amount: "4.500", currency: "BHD", state: PaymentIntent_State.REQUIRES_ACTION, description: "Coffee beans", email: "abualbaqa.alrundi@example.com", at: new Date(2026, 11, 7, 9, 12) },
  { id: "3", amount: "120.00", currency: "SAR", state: PaymentIntent_State.PROCESSING, description: "Workshop seat", email: "abualbaqa.alrundi@example.com", at: new Date(2026, 11, 6, 18, 3) },
  { id: "4", amount: "9.900", currency: "BHD", state: PaymentIntent_State.CANCELED, description: "Gift card", email: "abualbaqa.alrundi@example.com", at: new Date(2026, 11, 6, 11, 27) },
]
