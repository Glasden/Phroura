// Installed by phroura setup. OpenCode 2 TUI route bridge.
import { chmodSync, lstatSync, mkdirSync, unlinkSync } from 'node:fs'
import { createServer } from 'node:net'
import { homedir } from 'node:os'
import { join } from 'node:path'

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

    function current() {
      const route = context.ui.router.current()
      let state
      if (route.type === 'session') {
        const waiting = context.data.session.permission.list(route.sessionID)?.length ||
          context.data.session.form.list(route.sessionID)?.length
        state = waiting ? 'waiting' : context.data.session.status(route.sessionID)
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

    const server = createServer((socket) => {
      socket.setTimeout(1500, () => socket.destroy())
      socket.on('error', () => socket.destroy())
      socket.once('data', async (request) => {
        try {
          if (request.length !== 1) return socket.destroy()
          let state = current()
          if (request[0] === 1) {
            const info = await context.client.server.info({ signal: AbortSignal.timeout(1000) })
            state = { ...current(), serverPID: info.pid, serverVersion: info.version }
          } else if (request[0] !== 0) {
            return socket.destroy()
          }
          socket.end(JSON.stringify(state) + '\n')
        } catch {
          socket.destroy()
        }
      })
    })
    server.on('error', () => server.close())
    // The directory is private even before the socket's permissions are set.
    server.listen(name, () => {
      try { chmodSync(name, 0o600) } catch { server.close() }
    })
    return () => server.close()
  },
}
