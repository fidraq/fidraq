const bareHost = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/

export function hostFrom(input: string): string {
  const value = input.trim().toLowerCase()
  if (!value.includes("/")) return value
  try {
    return new URL(value.includes("://") ? value : `https://${value}`).hostname
  } catch {
    return value
  }
}

export function isHost(value: string): boolean {
  return bareHost.test(value)
}
