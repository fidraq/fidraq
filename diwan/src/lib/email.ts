const emailShape = /^[^\s@\p{Cc}]+@[^\s@\p{Cc}]+\.[^\s@\p{Cc}]+$/u

export function looksLikeEmail(text: string) {
  return emailShape.test(text.trim()) && text.trim().length <= 320
}
