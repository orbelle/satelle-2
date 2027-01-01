package factory

func init() {
	Hooked["pi"] = &Hooks{File: ".pi/extensions/satelle-owns.ts", Each: []HookLine{{Name: ownsName}}, whole: piExtension}
}

const piExtension = `import { spawn } from "node:child_process";

const judged = (command, cwd) => new Promise((resolve, reject) => {
  const child = spawn("satelle", ["` + ChangesCommand + `"], { cwd, timeout: 30000, killSignal: "SIGKILL" });
  let out = "";
  let fault = "";
  child.stdout.setEncoding("utf8").on("data", (text) => { out += text; });
  child.stderr.setEncoding("utf8").on("data", (text) => { fault += text; });
  child.stdin.on("error", () => {});
  child.on("error", reject);
  child.on("close", (status, signal) => {
    if (status === 0) {
      resolve(out);
    } else {
      reject(new Error(fault.trim() || "satelle ` + ChangesCommand + ` ended with " + (signal ?? status)));
    }
  });
  child.stdin.end(JSON.stringify({ tool_input: { command } }));
});

export default function (pi) {
  pi.on("tool_call", async (event, ctx) => {
    if (event.toolName !== "bash") {
      return undefined;
    }
    try {
      const out = await judged(event.input.command, ctx.cwd);
      const said = out.trim() === "" ? {} : JSON.parse(out).hookSpecificOutput;
      if (said.permissionDecision === "deny") {
        return { block: true, reason: said.permissionDecisionReason };
      }
    } catch (error) {
      if (ctx.hasUI) {
        ctx.ui.notify(error.message, "warning");
      } else {
        console.error(error.message);
      }
    }
    return undefined;
  });
}
`
