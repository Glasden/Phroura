// Installed by phroura setup. OpenCode 2 TUI route bridge.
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
        sessionID: route.type === 'session' ? route.sessionID : undefined,
        state,
      }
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
            if (operation !== 2) {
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
          if (size > maxSubmitRequest) return socket.destroy()
          chunks.push(request)
          const end = request.indexOf(10)
          if (end === -1) return
          if (end !== request.length - 1) return socket.destroy()
          socket.off('data', onData)
          const body = JSON.parse(utf8.decode(Buffer.concat(chunks)))
          if (typeof body?.text !== 'string' || body.text.length === 0) return socket.destroy()
          if (performance.now() - started >= 3000) return socket.destroy()
          const reply = await submitFirst(body.text)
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
