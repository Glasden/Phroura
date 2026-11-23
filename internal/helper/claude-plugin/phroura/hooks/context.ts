import type { EngineInterface, Register } from 'claude-code'

let pending = Promise.resolve()

async function report($: EngineInterface) {
  const sessionId = await $.session.id()
  const usage = await $.session.usage({ breakdown: 'summary' })
  const b = usage.context.breakdown
  if (!b || typeof b.isAutoCompactEnabled !== 'boolean') return
  const autoCompact = b.isAutoCompactEnabled
  if (autoCompact && b.autoCompactThreshold === undefined) return
  // The ring in the session stats tab (ADR-0101); Phroura branches on kind, never on name.
  const categories = Array.isArray(b.categories)
    ? b.categories.map((c) => ({ name: c.name, tokens: Math.round(c.tokens), kind: c.kind }))
    : undefined
  const home = await $.env.get('HOME')
  if (!home || !home.startsWith('/')) return
  const stdin = JSON.stringify({
    agent: { kind: 'claude', sessionId },
    context: {
      window: usage.context.window,
      compactWindow: b.rawMaxTokens,
      autoCompact,
      ...(autoCompact ? { threshold: b.autoCompactThreshold } : {}),
      ...(categories ? { categories } : {}),
    },
  })
  await $.process.run([home + '/.phroura/bin/phroura', 'context'], { stdin, timeoutMs: 3000 })
}

function schedule($: EngineInterface) {
  try {
    $.clock.after(0, () => {
      pending = pending.then(() => report($)).catch(() => {})
    })
  } catch {}
}

export const register: Register = (on) => {
  on('session.start', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
  on('session.measure', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
  on('command.run', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
  on('config.set', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
}
