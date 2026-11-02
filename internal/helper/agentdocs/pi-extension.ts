// phroura:managed: written by `phroura setup` and replaced on update. Edits are lost; delete this file to stop reporting.
// Tells the Phroura terminal what this pi session is doing (protocol appendix B).
import { spawn } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";

const helper = join(homedir(), ".phroura", "bin", "phroura");
const events: string[] = /*EVENTS*/;

function report(event: string, e: any, ctx: any): void {
  try {
    if (ctx?.mode !== "tui") return;
    const sessions = ctx.sessionManager;
    const envelope: Record<string, unknown> = {
      event,
      mode: ctx.mode,
      sessionId: sessions?.getSessionId?.(),
      sessionFile: sessions?.getSessionFile?.(),
      cwd: ctx.cwd,
    };
    if (event.startsWith("session_") && typeof e?.reason === "string") envelope.reason = e.reason;
    if (event === "ui_prompt_end" && typeof ctx.isIdle === "function") envelope.idle = ctx.isIdle();
    // Detached and not awaited: pi may exit right after session_shutdown.
    const child = spawn(helper, ["hook", "pi", JSON.stringify(envelope)], { detached: true, stdio: "ignore" });
    child.on("error", () => {});
    child.unref();
  } catch {
    // Never disturb the agent.
  }
}

export default function phroura(pi: any): void {
  for (const event of events) {
    pi.on(event, (e: any, ctx: any) => {
      report(event, e, ctx);
    });
  }
}
