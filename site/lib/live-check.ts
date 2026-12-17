// Only the filtered production status and two UTC timestamps are needed.
// Go emits RFC3339Nano, which can include up to nine fractional digits.
function timestamp(value: string) {
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value)) return NaN;
  const ms = Date.parse(value.replace(/(\.\d{3})\d+Z$/, "$1Z"));
  return Number.isFinite(ms) && new Date(ms).toISOString().slice(0, 19) === value.slice(0, 19) ? ms : NaN;
}

export function liveCheck(line: string, now = Date.now()) {
  const parts = line.trim().split(/\s+/);
  if (parts.length !== 3 || parts[0] !== "live") return null;
  const created = timestamp(parts[1]);
  const live = timestamp(parts[2]);
  if (!(created <= live && live <= now)) return null;
  return { created, seconds: Math.round((live - created) / 1000) };
}
