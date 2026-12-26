import { useEffect, useId, useRef, useState } from "react"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { useMutation } from "@connectrpc/connect-query"
import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt"
import { ArrowSquareOut, CircleNotch, EnvelopeSimple } from "@phosphor-icons/react"
import { cn } from "cn"
import { startEmailSignIn, verifyEmailCode } from "@fidraq/proto/fidraq/dashboard/auth/v1/auth-AuthService_connectquery"
import { useAppForm } from "@/components/form/form"
import { Button } from "@/components/ui/button"
import { InputOTP, InputOTPGroup, InputOTPSlot } from "@/components/ui/input-otp"
import { problemOf } from "@/core/errors"
import { signedIn } from "@/core/session/session"
import { legalUrls } from "@/core/config"
import { getLocale } from "@/paraglide/runtime"
import { formatTime } from "@/lib/format"
import { m } from "@/paraglide/messages"
import { isolate } from "@/lib/bidi"

export const Route = createFileRoute("/_auth/sign-in")({
  component: SignIn,
})

const emailPattern = /^[^\s@]+@[^\s@]+\.[^\s@]+$/
const easternDigits = /[٠-٩۰-۹]/g

function westernDigits(value: string) {
  return value.replace(easternDigits, (d) => String(d.charCodeAt(0) % 16)).replace(/\D/g, "")
}

const marker = "\u0000email\u0000"
function LegalLine({ urls }: { urls: { terms: string; privacy: string } }) {
  const links = new Map([
    ["terms", { href: urls.terms, label: m.sign_in_terms() }],
    ["privacy", { href: urls.privacy, label: m.sign_in_privacy() }],
  ])
  const parts = m.sign_in_legal({ terms: "\u0000terms\u0000", privacy: "\u0000privacy\u0000" }).split("\u0000")
  return (
    <p className="text-sm text-muted-foreground">
      {parts.map((part, i) => {
        const link = i % 2 === 1 ? links.get(part) : undefined
        return link ? (
          <a key={i} href={link.href} target="_blank" rel="noopener" className="text-foreground underline underline-offset-4">
            {link.label}
          </a>
        ) : (
          part
        )
      })}
    </p>
  )
}

function WithEmail({ text, email }: { text: string; email: string }) {
  const [before, after = ""] = text.split(marker)
  return (
    <>
      {before}
      <bdi dir="ltr" className="font-medium whitespace-nowrap text-foreground">
        {email}
      </bdi>
      {after}
    </>
  )
}

function SignIn() {
  const [sent, setSent] = useState<{ email: string; started: Started } | null>(null)
  if (sent === null) return <EmailStep onSent={(email, started) => setSent({ email, started })} />
  return <CodeStep key={sent.email} email={sent.email} started={sent.started} onOtherEmail={() => setSent(null)} />
}

function EmailStep({ onSent }: { onSent: (email: string, started: Started) => void }) {
  const legal = legalUrls(getLocale())
  const start = useMutation(startEmailSignIn)
  const form = useAppForm({
    defaultValues: { email: "" },
    validators: {
      onSubmitAsync: async ({ value }) => {
        const email = value.email.trim()
        try {
          const response = await start.mutateAsync({ email })
          onSent(email, startedFrom(response))
          return undefined
        } catch (err) {
          return problemOf(err).message
        }
      },
    },
  })

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-2">
        <h1 className="text-title">{m.sign_in_title()}</h1>
        <p className="text-base text-muted-foreground">{m.sign_in_subtitle()}</p>
      </div>
      <form
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        <form.AppField name="email" validators={{ onChange: ({ value }) => (emailPattern.test(value.trim()) ? undefined : m.sign_in_email_invalid()) }}>
          {(field) => (
            <field.TextField
              label={m.sign_in_email_label()}
              type="email"
              autoComplete="email"
              placeholder={m.sign_in_email_placeholder()}
              autoFocus
              className="h-10 px-3 text-base md:text-base"
              dir="ltr"
            />
          )}
        </form.AppField>
        <form.AppForm>
          <div className="min-h-5">
            <form.FormError />
          </div>
          <form.SubmitButton size="lg" pending={m.sign_in_sending()}>
            {m.sign_in_continue()}
          </form.SubmitButton>
        </form.AppForm>
        {legal && <LegalLine urls={legal} />}
      </form>
    </div>
  )
}

type Started = { resendAt: Date; expiresAt: Date }

function startedFrom(response: { resendTime?: Timestamp; expireTime?: Timestamp }): Started {
  const now = Date.now()
  const within = (at: Timestamp | undefined, most: number) => new Date(Math.min(at ? timestampDate(at).getTime() : now, now + most))
  return { resendAt: within(response.resendTime, 60_000), expiresAt: within(response.expireTime, 15 * 60_000) }
}

function useNow(every: number) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), every)
    return () => window.clearInterval(timer)
  }, [every])
  return now
}

function countdown(ms: number) {
  const seconds = Math.max(0, Math.ceil(ms / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`
}

const inboxes: { domains: string[]; label: () => string; url: string }[] = [
  { domains: ["gmail.com", "googlemail.com"], label: m.sign_in_open_gmail, url: "https://mail.google.com/mail/u/{email}/#search/from%3Ano-reply%40fidraq.com+newer_than%3A1h" },
  { domains: ["outlook.com", "hotmail.com", "live.com", "msn.com"], label: m.sign_in_open_outlook, url: "https://outlook.live.com/mail/0/" },
]

function inboxFor(email: string) {
  const domain = email.split("@")[1]?.toLowerCase() ?? ""
  return inboxes.find((inbox) => inbox.domains.includes(domain))
}

type Status = { tone: "error" | "info"; text: string } | null

function CodeStep({ email, started: first, onOtherEmail }: { email: string; started: Started; onOtherEmail: () => void }) {
  const navigate = useNavigate()
  const verify = useMutation(verifyEmailCode)
  const resend = useMutation(startEmailSignIn)
  const [started, setStarted] = useState(first)
  const [code, setCode] = useState("")
  const [ended, setEnded] = useState<"expired" | "paused" | null>(null)
  const [status, setStatus] = useState<Status>(null)
  const boxes = useRef<HTMLInputElement>(null)
  const resendLink = useRef<HTMLButtonElement>(null)
  const now = useNow(1000)
  const statusId = useId()
  const resendIn = started.resendAt.getTime() - now
  const canResend = resendIn <= 0
  const inbox = inboxFor(email)

  useEffect(() => {
    if (ended === "expired" && canResend) resendLink.current?.focus()
  }, [ended, canResend])

  const submit = (value: string) => {
    setStatus(null)
    verify.mutate(
      { code: value },
      {
        onSuccess: () => {
          signedIn()
          void navigate({ to: "/" })
        },
        onError: (err) => {
          const problem = problemOf(err)
          setCode("")
          setStatus({ tone: "error", text: problem.message })
          if (problem.reason === "SIGN_IN_CODE_WRONG") {
            requestAnimationFrame(() => boxes.current?.focus())
            return
          }
          if (problem.reason === "SIGN_IN_CODE_EXPIRED") setEnded("expired")
          if (problem.reason === "SIGN_IN_CODES_PAUSED") setEnded("paused")
        },
      },
    )
  }

  const sendAgain = () => {
    resend.mutate(
      { email },
      {
        onSuccess: (response) => {
          setStarted(startedFrom(response))
          setEnded(null)
          setCode("")
          setStatus({ tone: "info", text: m.sign_in_code_resent() })
          requestAnimationFrame(() => boxes.current?.focus())
        },
        onError: (err) => setStatus({ tone: "error", text: problemOf(err).message }),
      },
    )
  }

  const line: Status = verify.isPending ? { tone: "info", text: m.sign_in_code_verifying() } : (status ?? { tone: "info", text: m.sign_in_code_expires({ time: isolate(formatTime(started.expiresAt)) }) })
  const invalid = status?.tone === "error" && ended === null

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-3">
        <h1 className="text-title">{m.sign_in_code_title()}</h1>
        <p className="text-base text-muted-foreground">
          <WithEmail text={m.sign_in_code_body({ email: marker })} email={email} />
        </p>
        {inbox && (
          <Button variant="outline" size="sm" className="self-start" asChild>
            <a href={inbox.url.replace("{email}", encodeURIComponent(email))} target="_blank" rel="noreferrer">
              <EnvelopeSimple className="size-4" />
              {inbox.label()}
              <ArrowSquareOut className="size-3.5 text-muted-foreground" />
            </a>
          </Button>
        )}
      </div>
      <div className="flex flex-col gap-3">
        <InputOTP
          ref={boxes}
          value={code}
          onChange={(value) => {
            setCode(westernDigits(value).slice(0, 6))
            if (status?.tone === "error") setStatus(null)
          }}
          onComplete={submit}
          pasteTransformer={(pasted) => westernDigits(pasted).slice(0, 6)}
          maxLength={6}
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          disabled={ended !== null || verify.isPending || resend.isPending}
          aria-label={m.sign_in_code_label()}
          aria-invalid={invalid}
          aria-describedby={statusId}
          containerClassName="w-fit gap-3 [direction:ltr]"
        >
          <InputOTPGroup>
            {[0, 1, 2].map((index) => (
              <InputOTPSlot key={index} index={index} aria-invalid={invalid} className={slot} />
            ))}
          </InputOTPGroup>
          <InputOTPGroup>
            {[3, 4, 5].map((index) => (
              <InputOTPSlot key={index} index={index} aria-invalid={invalid} className={slot} />
            ))}
          </InputOTPGroup>
        </InputOTP>
        <p id={statusId} aria-live="polite" className={cn("min-h-10 text-sm", line.tone === "error" ? "text-destructive" : "text-muted-foreground")}>
          <span key={line.text} className="flex items-start gap-1.5 duration-200 animate-in fade-in">
            {verify.isPending && <CircleNotch className="mt-0.5 size-3.5 shrink-0 animate-spin" />}
            {line.text}
          </span>
        </p>
      </div>
      <div className="flex flex-col items-start gap-2 text-sm">
        {ended === "paused" ? null : !canResend ? (
          <p className="text-muted-foreground tabular-nums">{m.sign_in_code_resend_in({ time: isolate(countdown(resendIn)) })}</p>
        ) : (
          <Button ref={resendLink} variant="link" className="h-auto p-0" disabled={resend.isPending || verify.isPending} onClick={sendAgain}>
            {resend.isPending && <CircleNotch className="size-3.5 animate-spin" />}
            {m.sign_in_code_resend()}
          </Button>
        )}
        <Button variant="link" className="h-auto p-0" onClick={onOtherEmail}>
          {m.sign_in_code_other_email()}
        </Button>
      </div>
    </div>
  )
}

const slot = "size-12 text-xl font-medium tabular-nums sm:size-13"
