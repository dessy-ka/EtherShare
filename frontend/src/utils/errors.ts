/** Turns whatever a backend call rejected with into a sentence fit for a toast. */
export function errorText(e: unknown): string {
  const raw = e instanceof Error ? e.message : typeof e === 'string' ? e : String(e);
  return raw.replace(/^(Error:\s*)+/i, '').trim() || 'Something went wrong';
}
