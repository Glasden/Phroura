// Installed by phroura setup. OpenCode 2 TUI route bridge.
import { createHash, randomUUID } from 'node:crypto'
import { chmodSync, lstatSync, mkdirSync, unlinkSync } from 'node:fs'
import { createServer } from 'node:net'
import { homedir } from 'node:os'
import { join } from 'node:path'

const maxSubmitRequest = 2 * 1024 * 1024
const utf8 = new TextDecoder('utf-8', { fatal: true })

export default {
  id: 'phroura.opencode',
  setup(context) {
    const pane = process.env.TMUX_PANE
    const tmux = process.env.TMUX?.split(',')[0]
    if (!/^%[0-9]+$/.test(pane ?? '') || !tmux || !process.getuid) return

    const uid = process.getuid()
    const instance = randomUUID()
    const directory = join(homedir(), '.phroura', 'run', 'opencode')
    mkdirSync(directory, { recursive: true, mode: 0o700 })
    const dir = lstatSync(directory)
    if (!dir.isDirectory() || dir.uid !== uid || (dir.mode & 0o777) !== 0o700) return
    const name = join(directory, `${process.pid}.sock`)
    const previous = lstatSync(name, { throwIfNoEntry: false })
    if (previous) {
      if (!previous.isSocket() || previous.uid !== uid) return
      unlinkSync(name)
    }

    // The home screen takes a first message only where the TUI's own submit and
    // its sessions are within reach (ADR-0076); elsewhere it tells no state.
    function homeEditor() {
      if (context.keymap.mode.current() !== 'base' ||
        typeof context.keymap.dispatch !== 'function' ||
        typeof context.data.session.get !== 'function' ||
        !context.keymap.commands().some((command) => command?.id === 'prompt.submit')) return
      const editor = context.renderer.currentFocusedEditor
      if (typeof editor?.setText === 'function') return editor
    }

    function current() {
      const route = context.ui.router.current()
      let state
      if (route.type === 'session') {
        const waiting = context.data.session.permission.list(route.sessionID)?.length ||
          context.data.session.form.list(route.sessionID)?.length
        state = waiting ? 'waiting' : context.data.session.status(route.sessionID)
      } else if (route.type === 'home') {
        try {
          if (homeEditor()) state = 'idle'
        } catch {}
      }
      return {
        version: 1,
        pid: process.pid,
        pane,
        tmux,
        modelBridge: typeof context.ui.model?.current === 'function' &&
          typeof context.ui.model?.variant?.set === 'function' &&
          typeof context.data.location?.model?.list === 'function',
        sessionID: route.type === 'session' ? route.sessionID : undefined,
        state,
      }
    }

    function modelSnapshot(request) {
      const here = current()
      const route = context.ui.router.current()
      if ((request.sessionID ? route.type !== 'session' : route.type !== 'home') ||
        (here.sessionID ?? '') !== (request.sessionID ?? '')) return { reason: 'changed' }
      if (route.type === 'home' && here.state !== 'idle') return { reason: 'changed' }
      if (!here.modelBridge) return { reason: 'unknown' }
      const selection = context.ui.model.current()
      if (!selection || !validToken(selection.providerID, 256) || selection.providerID.includes('/') ||
        !validToken(selection.modelID, 256)) return { reason: 'unknown' }
      const id = selection.providerID + '/' + selection.modelID
      const effort = selection.variant === 'default' ? '' : selection.variant ?? ''
      if (!validToken(id, 256) || (effort && !validToken(effort, 64))) return { reason: 'unknown' }
      const loc = context.location ?? context.data.location.default()
      const binding = createHash('sha256').update(JSON.stringify([instance, process.pid, tmux, pane,
        request.sessionID ?? '', loc?.directory, loc?.workspaceID, id, effort])).digest('hex')
      const result = { current: { id, effort }, binding, models: [] }
      if (request.currentOnly) return result
      const catalog = context.data.location.model.list(loc)
      // The project catalog is populated by the native TUI. It may still be loading.
      if (!catalog) return { reason: 'unknown' }
      const selected = catalog.find(m => m.providerID === selection.providerID && m.id === selection.modelID)
      result.current.name = displayName(selected?.name)
      const seen = new Set()
      let bytes = 0
      function append(m) {
        if (!m || !validToken(m.providerID, 256) || m.providerID.includes('/') || !validToken(m.id, 256)) return
        const id = m.providerID + '/' + m.id
        if (!validToken(id, 256) || seen.has(id)) return
        const efforts = []
        for (const v of m.variants ?? []) {
          if (v.id !== 'default' && validToken(v.id, 64) && !efforts.includes(v.id)) efforts.push(v.id)
          if (efforts.length === 32) break
        }
        const option = { id, name: displayName(m.name), efforts }
        bytes += Buffer.byteLength(JSON.stringify(option)) + 1
        if (bytes > 384 * 1024) return
        seen.add(id)
        result.models.push(option)
      }
      append(selected)
      if (route.type === 'session') {
        for (const m of catalog) {
          if (result.models.length >= 512 || bytes > 384 * 1024) break
          if (m.status !== 'deprecated') append(m)
        }
      }
      return result
    }

    async function selectModel(request) {
      const before = modelSnapshot(request)
      if (before.reason) return before
      if (request.sessionID) {
        // The helper verified this session's persisted model. Keep a native
        // selection made meanwhile, even when the SSE projection is behind.
        if (request.nativeMenu || current().state !== 'idle') return { reason: 'changed' }
        if (before.current.id === request.model && before.current.effort === (request.effort ?? '')) return { sent: true, current: before.current }
      } else if (!homeEditor()) return { reason: 'changed' }
      if (before.binding !== request.binding) return { reason: 'changed' }
      if (request.nativeMenu) {
        if (!context.keymap.commands().some(c => c.id === 'model.list')) return { reason: 'unknown' }
        await context.keymap.dispatch('model.list')
        if (context.ui.router.current().type !== 'home' || context.keymap.mode.current() !== 'modal') return { reason: 'unknown' }
        return { sent: true }
      }
      if (before.current.id !== request.model || request.effort === 'default' ||
        !context.ui.model.variant.set(request.effort || undefined)) return { reason: 'changed' }
      const after = modelSnapshot(request)
      if (after.current?.id !== request.model || after.current?.effort !== (request.effort ?? '')) return { reason: 'unknown' }
      return { sent: true, current: after.current }
    }

    function validToken(s, max) {
      return typeof s === 'string' && s.length > 0 && Buffer.byteLength(s) <= max && !/[\s\p{Cc}\p{Cf}]/u.test(s)
    }

    function displayName(s) {
      return typeof s === 'string' && Buffer.byteLength(s) <= 64 && !/[\p{Cc}\p{Cf}]/u.test(s) ? s : ''
    }

    async function submitFirst(text) {
      const unknown = { version: 1, sent: false, reason: 'unknown' }
      try {
        const editor = context.ui.router.current().type === 'home' && homeEditor()
        if (!editor) return { version: 1, sent: false, reason: 'changed' }
        // The session this submit starts is created after now; a second covers
        // the server's clock.
        const since = Date.now() - 1000
        editor.setText(text)
        const deadline = performance.now() + 2000
        let failed = false
        Promise.resolve(context.keymap.dispatch('prompt.submit')).catch(() => { failed = true })
        while (performance.now() < deadline) {
          await new Promise((resolve) => setTimeout(resolve, Math.min(25, deadline - performance.now())))
          if (failed || performance.now() >= deadline) break
          const route = context.ui.router.current()
          if (route.type !== 'session') continue
          const created = context.data.session.get(route.sessionID)?.time?.created
          if (typeof created !== 'number') continue
          // A session opened by hand meanwhile is not one this message started.
          if (created < since) break
          return { version: 1, sent: true, sessionID: route.sessionID }
        }
      } catch {}
      return unknown
    }

    const server = createServer((socket) => {
      const started = performance.now()
      const expire = () => socket.destroy()
      let timeout = setTimeout(expire, 1500)
      socket.once('close', () => clearTimeout(timeout))
      socket.on('error', () => socket.destroy())
      let operation
      let size = 1 // Operation byte.
      const chunks = []

      async function onData(request) {
        try {
          if (operation === undefined) {
            operation = request[0]
            if (operation !== 2 && operation !== 3 && operation !== 4) {
              if (request.length !== 1 || (operation !== 0 && operation !== 1)) return socket.destroy()
              socket.off('data', onData)
              let state = current()
              if (operation === 1) {
                const info = await context.client.server.info({ signal: AbortSignal.timeout(1000) })
                state = { ...current(), serverPID: info.pid, serverVersion: info.version }
              }
              return socket.end(JSON.stringify(state) + '\n')
            }
            clearTimeout(timeout)
            timeout = setTimeout(expire, 3000 - (performance.now() - started))
            request = request.subarray(1)
          }
          if (request.length === 0) return
          size += request.length
          if (size > (operation === 2 ? maxSubmitRequest : 8192)) return socket.destroy()
          chunks.push(request)
          const end = request.indexOf(10)
          if (end === -1) return
          if (end !== request.length - 1) return socket.destroy()
          socket.off('data', onData)
          const body = JSON.parse(utf8.decode(Buffer.concat(chunks)))
          if (performance.now() - started >= 3000) return socket.destroy()
          let reply
          if (operation === 2) {
            if (typeof body?.text !== 'string' || body.text.length === 0) return socket.destroy()
            reply = await submitFirst(body.text)
          } else if (operation === 3) {
            reply = { version: 1, ...modelSnapshot(body) }
          } else {
            reply = { version: 1, ...await selectModel(body) }
          }
          if (!socket.destroyed) socket.end(JSON.stringify(reply) + '\n')
        } catch {
          socket.destroy()
        }
      }
      socket.on('data', onData)
    })
    server.on('error', () => server.close())
    // The directory is private even before the socket's permissions are set.
    server.listen(name, () => {
      try { chmodSync(name, 0o600) } catch { server.close() }
    })
    return () => server.close()
  },
}
