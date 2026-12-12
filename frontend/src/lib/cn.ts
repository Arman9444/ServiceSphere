/** Tiny className joiner (no tailwind-merge: we avoid conflicting utilities by design). */
export function cn(...parts: (string | false | null | undefined | 0)[]): string {
  return parts.filter(Boolean).join(" ");
}
