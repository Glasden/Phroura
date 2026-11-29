import type { EngineInterface, Register } from 'claude-code'

let pending = Promise.resolve()
// The engine refuses a module that reads a noun of $ as a value, so the
// command noun is only ever called; a Claude Code without it throws a
// TypeError there.
let noCommands = false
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
  if (noCommands) return
  const sessionId = await $.session.id()
  let list: Awaited<ReturnType<EngineInterface['command']['list']>>
  try {
    list = await $.command.list()
  } catch (err) {
    if (err instanceof TypeError) noCommands = true
    return
  }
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
  if (noCommands) return
  try {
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

// followSession reports again once the process goes on under a new session id
// after a /clear or a resume, looking every 250 ms for three seconds.
function followSession($: EngineInterface, ended: string, delay = 0, tries = 12) {
  try {
    $.clock.after(delay, () => {
      pending = pending.then(async () => {
        if (await $.session.id() === ended) {
          if (tries > 1) followSession($, ended, 250, tries - 1)
          return
        }
        await report($)
        if (!noCommands && !commandTimer) await reportCommands($, commandGeneration)
      }).catch(() => {})
    })
  } catch {}
}

export const register: Register = (on) => {
  on('session.start', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    schedule($, async () => {
      commandSessionId = await $.session.id()
    })
    scheduleCommandBatch($)
    return result
  })
  on('session.measure', async ($, e, next) => {
    const result = await next(e)
    schedule($)
    return result
  })
  // Not command.run: hooking it makes Claude record a slash command queued
  // mid-turn without its text (2.1.332, S44 level 3).
  on('session.end', async ($, e, next) => {
    const result = await next(e)
    if (e.reason === 'clear' || e.reason === 'resume') followSession($, e.sessionId)
    return result
  })
  // /compact runs no turn, so no session.measure follows it.
  on('session.compact', async ($, e, next) => {
    const result = await next(e)
    if (e.agentId === undefined) schedule($)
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
        if (!noCommands) {
          descriptions.set(e.command, { hint: result.argumentHint, hidden: result.isHidden, immediate: e.immediate })
          scheduleCommandBatch($)
        }
      } catch {}
      return result
    })
  } catch {}
}
