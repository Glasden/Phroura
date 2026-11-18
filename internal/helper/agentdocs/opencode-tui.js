// Installed by phroura setup. OpenCode 2 TUI route bridge.
import { createHash, randomUUID } from 'node:crypto'
import {
  chmodSync, closeSync, constants, fchmodSync, fstatSync, lstatSync, mkdirSync, openSync, readFileSync, readSync,
  renameSync, unlinkSync, writeFileSync,
} from 'node:fs'
import { createServer } from 'node:net'
import { homedir } from 'node:os'
import { join } from 'node:path'

const maxSubmitRequest = 2 * 1024 * 1024
const utf8 = new TextDecoder('utf-8', { fatal: true })
// OpenCode keeps its recently used models here (ADR-0080).
const modelStore = join(process.env.XDG_STATE_HOME || join(homedir(), '.local', 'state'), 'opencode', 'model.json')
const maxModelStore = 256 * 1024
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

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

    // The home screen changes model with the TUI's own "next recently used
    // model" commands; a model not in that list is put first in OpenCode's
    // store, as its model menu does (ADR-0080). Undefined when that is out of
    // reach: the commands are missing or the store is not what is expected.
    // OpenCode's recent models (ADR-0080): the regular file itself, not a link
    // in its place, checked and read through one descriptor, bounded. The
    // directories on the way are the user's own, which the TUI follows too.
    function readModelStore() {
      let fd
      try {
        fd = openSync(modelStore, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK)
      } catch (error) {
        return error?.code === 'ENOENT' ? { value: { recent: [] }, mode: 0o600 } : undefined
      }
      try {
        const info = fstatSync(fd)
        if (!info.isFile() || info.size > maxModelStore) return
        const buffer = Buffer.alloc(maxModelStore + 1)
        let size = 0
        for (let n; size < buffer.length && (n = readSync(fd, buffer, size, buffer.length - size, null)) > 0;) size += n
        if (size > maxModelStore) return
        const value = JSON.parse(utf8.decode(buffer.subarray(0, size)))
        if (!value || typeof value !== 'object' || Array.isArray(value) || !Array.isArray(value.recent)) return
        return { value, mode: info.mode & 0o777 }
      } catch {
        return
      } finally {
        closeSync(fd)
      }
    }

    function homeModelStore() {
      const ids = new Set(context.keymap.commands().map((command) => command?.id))
      if (!ids.has('model.cycle_recent') || !ids.has('model.cycle_recent_reverse')) return
      return readModelStore()
    }

    // Settles true with the promise, false when it fails or ms pass first.
    function within(promise, ms) {
      let timer
      return Promise.race([
        Promise.resolve(promise).then(() => true, () => false),
        new Promise((resolve) => { timer = setTimeout(() => resolve(false), Math.max(0, ms)) }),
      ]).finally(() => clearTimeout(timer))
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
      // The project catalog is populated by the native TUI. It may still be
      // loading; a light read names the model too when it can.
      const catalog = context.data.location.model.list(loc)
      const selected = catalog?.find(m => m.providerID === selection.providerID && m.id === selection.modelID)
      const name = displayName(selected?.name)
      if (name) result.current.name = name
      if (request.currentOnly) return result
      if (!catalog) return { reason: 'unknown' }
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
      // A current model the catalog no longer has is still listed.
      append(selected ?? { providerID: selection.providerID, id: selection.modelID })
      if (route.type === 'session' || homeModelStore()) {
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
      if (request.effort === 'default') return { reason: 'changed' }
      if (before.current.id !== request.model) {
        if (request.sessionID) return { reason: 'changed' }
        const moved = await moveHomeModel(request)
        if (moved) return moved
      }
      if (!context.ui.model.variant.set(request.effort || undefined)) return { reason: 'changed' }
      const after = modelSnapshot(request)
      if (after.current?.id !== request.model || after.current?.effort !== (request.effort ?? '')) return { reason: 'unknown' }
      return { sent: true, current: after.current }
    }

    function currentModelID() {
      const m = context.ui.model.current()
      return m ? m.providerID + '/' + m.modelID : undefined
    }

    async function moveHomeModel(request) {
      const deadline = performance.now() + 1500
      const left = () => deadline - performance.now()
      const store = homeModelStore()
      const loc = context.location ?? context.data.location.default()
      const catalog = context.data.location.model.list(loc)
      if (!store || !catalog) return { reason: 'unknown' }
      const key = (m) => m && typeof m.providerID === 'string' && typeof m.modelID === 'string' ? m.providerID + '/' + m.modelID : undefined
      const target = catalog.find((m) => m.providerID + '/' + m.id === request.model && m.status !== 'deprecated')
      if (!target) return { reason: 'changed' }
      const efforts = (target.variants ?? []).map((v) => v.id)
      if (request.effort && !efforts.includes(request.effort)) return { reason: 'changed' }
      let recent = store.value.recent
      if (!recent.some((m) => key(m) === request.model)) {
        // As the native menu does: first, without duplicates, ten at most.
        // Entries it cannot read stay as they were.
        const seen = new Set()
        recent = [{ providerID: target.providerID, modelID: target.id }, ...recent].filter((m) => {
          const k = key(m)
          if (k === undefined) return true
          if (seen.has(k)) return false
          seen.add(k)
          return true
        }).slice(0, 10)
        const data = JSON.stringify({ ...store.value, recent })
        // The next read must still take it.
        if (Buffer.byteLength(data) > maxModelStore) return { reason: 'unknown' }
        // Write beside it and rename, so the TUI never reads half a file. The
        // temporary name is this call's alone; only what it made is removed.
        const temp = modelStore + '.phroura-' + randomUUID()
        let made = false
        try {
          const fd = openSync(temp, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o600)
          made = true
          try {
            writeFileSync(fd, data)
            // Explicitly: the mode given to open passes through the umask.
            fchmodSync(fd, store.mode)
          } finally {
            closeSync(fd)
          }
          // Too late to switch: the store stays as it was.
          if (left() <= 0) throw new Error('deadline')
          renameSync(temp, modelStore)
          made = false
        } catch {
          if (made) try { unlinkSync(temp) } catch {}
          return { reason: 'unknown' }
        }
        // The TUI watches the directory and reads the file again after 50 ms.
        await sleep(60)
      }
      const available = new Set(catalog.map((m) => m.providerID + '/' + m.id))
      const list = recent.map(key).filter((id) => id && available.has(id))
      while (left() > 0) {
        if (context.ui.router.current().type !== 'home' || !homeEditor()) return { reason: 'changed' }
        const now = currentModelID()
        if (now === request.model) return
        const k = list.indexOf(now), t = list.indexOf(request.model), n = list.length
        if (t < 0) return { reason: 'unknown' }
        const forward = k < 0 ? t + 1 : (t - k + n) % n
        const backward = k < 0 ? n - t : (k - t + n) % n
        const reverse = backward < forward
        const expected = k < 0 ? list[reverse ? n - 1 : 0] : list[(k + (reverse ? -1 : 1) + n) % n]
        // A command that does not return in time ends the switch.
        if (!await within(context.keymap.dispatch(reverse ? 'model.cycle_recent_reverse' : 'model.cycle_recent'), left())) {
          return { reason: 'unknown' }
        }
        // Off course: the TUI has not read the store again yet.
        if (currentModelID() !== expected) await sleep(Math.max(0, Math.min(100, left())))
      }
      return { reason: 'unknown' }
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
