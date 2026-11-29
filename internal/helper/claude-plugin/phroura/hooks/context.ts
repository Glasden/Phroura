import type { EngineInterface, Register } from 'claude-code'

let pending = Promise.resolve()
let commandSessionId: string | undefined
let commandTimer: ReturnType<EngineInterface['clock']['after']> | undefined
let commandGeneration = 0
const descriptions = new Map<string, { hint?: string, hidden: boolean, immediate: boolean }>()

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

async function reportCommands($: EngineInterface, generation: number) {
  if (typeof $.command?.list !== 'function') return
  const sessionId = await $.session.id()
  const list = await $.command.list()
  const home = await $.env.get('HOME')
  if (!home || !home.startsWith('/') || !Array.isArray(list)) return
  if (sessionId !== await $.session.id() || generation !== commandGeneration) return
  commandSessionId = sessionId
  const commands = list.flatMap(({ name, description, source, plugin }) => {
    const detail = descriptions.get(name)
    if (detail?.hidden) return []
    return [{ name, description, source, plugin, hint: detail?.hint, immediate: detail?.immediate }]
  })
  const stdin = JSON.stringify({ sessionId, commands })
  await $.process.run([home + '/.phroura/bin/phroura', 'commands'], { stdin, timeoutMs: 3000 })
}

function schedule($: EngineInterface, task = () => report($)) {
  try {
    $.clock.after(0, () => {
      pending = pending.then(task).catch(() => {})
    })
  } catch {}
}

function scheduleCommandBatch($: EngineInterface) {
  try {
    if (typeof $.command?.list !== 'function') return
    const generation = ++commandGeneration
    commandTimer?.cancel()
    commandTimer = undefined
    commandTimer = $.clock.after(1000, () => {
      if (generation !== commandGeneration) return
      commandTimer = undefined
      schedule($, () => reportCommands($, generation))
    })
  } catch {}
}

export const register: Register = (on) => {
  on('session.start', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    schedule($, async () => {
      if (typeof $.command?.list === 'function') commandSessionId = await $.session.id()
    })
    scheduleCommandBatch($)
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
    schedule($, async () => {
      if (typeof $.command?.list !== 'function') return
      const sessionId = await $.session.id()
      if (sessionId !== commandSessionId && !commandTimer) {
        await reportCommands($, commandGeneration)
      }
    })
    return result
  })
  on('config.set', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
  try {
    on('command.describe', async ($, e, next) => {
      const result = await next(e)
      try {
        if (typeof $.command?.list === 'function') {
          descriptions.set(e.command, { hint: result.argumentHint, hidden: result.isHidden, immediate: e.immediate })
          scheduleCommandBatch($)
        }
      } catch {}
      return result
    })
  } catch {}
}
