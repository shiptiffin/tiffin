export function collector(script?: string): string | null {
  if (!script) return null;
  try {
    const url = new URL(script);
    if (url.protocol !== "https:" || url.pathname !== "/script.js" || url.username || url.password) return null;
    return url.origin + "/e";
  } catch {
    return null;
  }
}

// Only fixed public paths and published guide slugs. Never send a checkout
// ID, a return URL, a one-time code, a hash, copied text or an account ID.
export function visitPath(path: string) {
  const clean = path.split(/[?#]/, 1)[0];
  if (/^\/(?:[a-z-]+|(?:docs|guides|compare)\/[a-z0-9-]+)?$/.test(clean)) return clean;
  return null;
}

export function navigation(previous: string | null, next: string) {
  return previous !== null && previous !== next ? visitPath(next) : null;
}
