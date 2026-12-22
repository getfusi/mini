export function text(value: unknown): string {
  return typeof value === "string" ? value : "";
}

export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value) && !JSON.isRawJSON?.(value);
}

export function isNumber(value: unknown): boolean {
  return typeof value === "number" || JSON.isRawJSON?.(value) === true;
}

// TypeScript's library doesn't declare these yet, and browsers from before 2025 may lack them.
declare global {
  interface JSON {
    rawJSON?(text: string): object;
    isRawJSON?(value: unknown): boolean;
    parse(text: string, reviver: (key: string, value: unknown, context?: { source?: string }) => unknown): unknown;
  }
}

// parseExactJSON keeps the digits of a number too long for JavaScript, which would round a long id:
// JSON.stringify writes them back as they came.
export function parseExactJSON(text: string): unknown {
  return JSON.parse(text, (_key, value, context) => {
    const source = context?.source ?? "";
    const rounded = typeof value === "number" && String(value) !== source && source.replace(/\D/g, "").length > 15;
    return rounded && JSON.rawJSON ? JSON.rawJSON(source) : value;
  });
}

export function isArray(value: unknown): value is readonly unknown[] {
  return Array.isArray(value);
}

export function field(value: unknown, key: string): unknown {
  return typeof value === "object" && value !== null ? (Reflect.get(value, key) as unknown) : undefined;
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return n === 1 ? one : many;
}

export function toggled<T>(names: Iterable<T>, name: T): Set<T> {
  const next = new Set(names);
  if (!next.delete(name)) next.add(name);
  return next;
}

export function without<T>(names: Iterable<T>, name: T): Set<T> {
  const next = new Set(names);
  next.delete(name);
  return next;
}

// The same rule as mini's config.ValidServerName, so a link's server name is shown only when it could be one.
export const SERVER_NAME = /^_?[a-zA-Z0-9-]+(_[a-zA-Z0-9-]+)*$/;

export function isServerName(name: unknown): name is string {
  return typeof name === "string" && SERVER_NAME.test(name);
}
