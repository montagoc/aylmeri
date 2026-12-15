// The one way the interface talks to Aylmeri. Every call returns a
// result or throws a Problem that already has a title, a detail and,
// where there is one, a fix.
export class Problem extends Error {
  constructor(p) {
    super((p && p.title) || 'That did not work');
    this.title = this.message;
    this.detail = (p && p.detail) || '';
    this.fix = (p && p.fix) || '';
    this.raw = (p && p.raw) || '';
  }
}

export async function call(name, args) {
  let raw;
  try {
    raw = await window.go.main.Bridge.Call(name, JSON.stringify(args ?? {}));
  } catch (e) {
    throw new Problem({ title: 'Aylmeri did not answer', detail: String(e && e.message || e) });
  }
  const reply = JSON.parse(raw);
  if (!reply.ok) throw new Problem(reply.problem);
  return reply.result;
}

export function on(name, fn) { return window.runtime.EventsOn(name, fn); }

export function asProblem(e) {
  return e instanceof Problem ? e : new Problem({ title: 'Something went wrong in the interface', detail: String(e && e.message || e), raw: String(e && e.stack || '') });
}
