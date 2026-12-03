#!/usr/bin/env node
// Smoke test of a packaged plewtus: `version` prints the expected version, an
// unknown command exits 2, and `plewtus mcp` answers an MCP handshake and
// tools/list over stdio with nothing but JSON-RPC on stdout, then exits 0 when
// stdin closes (and, outside Windows, on SIGTERM).
//
//   --binary <path>   test a binary directly, or
//   --npm <dir>       install the launcher and this platform's package from a
//                     stage.mjs directory (npm pack + npm install, as a user
//                     would get them) and test through the launcher and npx.
//   --version <x>     the version the binary must report (required)
//
// Usage: node npm/scripts/smoke.mjs --version 1.2.3 --binary dist/.../plewtus
//        node npm/scripts/smoke.mjs --version 1.2.3 --npm npm/dist
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { parseArgs } from "node:util";

const { values: args } = parseArgs({
  options: {
    binary: { type: "string" },
    npm: { type: "string" },
    version: { type: "string" },
  },
});
if (!args.version || !args.binary === !args.npm) {
  console.error("usage: smoke.mjs --version <x.y.z> (--binary <path> | --npm <dir>)");
  process.exit(2);
}

const isWindows = process.platform === "win32";
const TOOLS = ["crawl", "extract", "map", "scrape", "search"];
// Run in an empty directory, so no .env file is picked up.
const cwd = fs.mkdtempSync(path.join(os.tmpdir(), "plewtus-smoke-"));

function run(cmd, cmdArgs, { input = "", timeoutMs = 20000, shell = false } = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(cmd, cmdArgs, { cwd, shell, stdio: ["pipe", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (d) => (stdout += d));
    child.stderr.on("data", (d) => (stderr += d));
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`${cmd} ${cmdArgs.join(" ")} timed out\nstderr:\n${stderr}`));
    }, timeoutMs);
    child.on("error", reject);
    child.on("close", (code, signal) => {
      clearTimeout(timer);
      resolve({ code, signal, stdout, stderr });
    });
    child.stdin.end(input);
  });
}

// Starts `plewtus mcp`, sends one request at a time and waits for its answer.
function mcpSession(cmd, cmdArgs, shell) {
  const child = spawn(cmd, [...cmdArgs, "mcp"], { cwd, shell, stdio: ["pipe", "pipe", "pipe"] });
  let buffer = "";
  let stderr = "";
  const waiting = new Map();
  const nonJSON = [];
  child.stderr.on("data", (d) => (stderr += d));
  child.stdout.on("data", (d) => {
    buffer += d;
    let nl;
    while ((nl = buffer.indexOf("\n")) >= 0) {
      const line = buffer.slice(0, nl).trim();
      buffer = buffer.slice(nl + 1);
      if (!line) continue;
      let msg;
      try {
        msg = JSON.parse(line);
      } catch {
        nonJSON.push(line);
        continue;
      }
      if (msg.id !== undefined && waiting.has(msg.id)) {
        waiting.get(msg.id)(msg);
        waiting.delete(msg.id);
      }
    }
  });
  const exited = new Promise((resolve) => child.on("close", (code, signal) => resolve({ code, signal })));
  return {
    child,
    exited,
    nonJSON,
    stderr: () => stderr,
    send(msg) {
      child.stdin.write(JSON.stringify(msg) + "\n");
    },
    request(id, method, params) {
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => reject(new Error(`no answer to ${method}\nstderr:\n${stderr}`)), 20000);
        waiting.set(id, (msg) => {
          clearTimeout(timer);
          resolve(msg);
        });
        this.send({ jsonrpc: "2.0", id, method, params });
      });
    },
  };
}

function check(ok, message) {
  if (!ok) throw new Error(message);
}

function withTimeout(promise, ms, what) {
  return Promise.race([promise, new Promise((_, reject) => setTimeout(() => reject(new Error(`${what} timed out`)), ms))]);
}

async function smoke(label, cmd, cmdArgs = [], shell = false) {
  console.log(`\n== ${label}: ${[cmd, ...cmdArgs].join(" ")}`);

  const v = await run(cmd, [...cmdArgs, "version"], { shell });
  check(v.code === 0, `version exited ${v.code}\n${v.stderr}`);
  check(v.stdout.startsWith(`plewtus ${args.version} `), `version printed ${JSON.stringify(v.stdout)}, want "plewtus ${args.version} ..."`);
  console.log(`ok   version: ${v.stdout.trim()}`);

  const bad = await run(cmd, [...cmdArgs, "no-such-command"], { shell });
  check(bad.code === 2, `an unknown command exited ${bad.code}, want 2`);
  console.log("ok   unknown command exits 2");

  const s = mcpSession(cmd, cmdArgs, shell);
  const init = await s.request(1, "initialize", {
    protocolVersion: "2025-06-18",
    capabilities: {},
    clientInfo: { name: "plewtus-smoke", version: "1.0.0" },
  });
  check(init.result?.serverInfo?.version === args.version, `initialize answered ${JSON.stringify(init)}`);
  s.send({ jsonrpc: "2.0", method: "notifications/initialized" });
  const list = await s.request(2, "tools/list", {});
  const names = (list.result?.tools ?? []).map((t) => t.name).sort();
  check(JSON.stringify(names) === JSON.stringify(TOOLS), `tools/list gave ${JSON.stringify(names)}, want ${JSON.stringify(TOOLS)}`);
  console.log(`ok   mcp handshake (protocol ${init.result.protocolVersion}), tools: ${names.join(", ")}`);
  s.child.stdin.end();
  const end = await withTimeout(s.exited, 15000, "mcp exit after stdin closed");
  check(end.code === 0, `mcp exited ${end.code ?? end.signal} after stdin closed, want 0\n${s.stderr()}`);
  check(s.nonJSON.length === 0, `stdout carried non-JSON lines: ${JSON.stringify(s.nonJSON)}`);
  console.log("ok   mcp exits 0 when stdin closes; stdout was JSON-RPC only");

  if (!isWindows && !shell) {
    const t = mcpSession(cmd, cmdArgs, shell);
    await t.request(1, "initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "plewtus-smoke", version: "1.0.0" } });
    t.child.kill("SIGTERM");
    const r = await withTimeout(t.exited, 15000, "mcp exit after SIGTERM");
    check(r.code === 0 || r.signal === "SIGTERM", `mcp ended with ${r.code ?? r.signal} after SIGTERM`);
    console.log(`ok   SIGTERM stops mcp (${r.code !== null ? `exit ${r.code}` : r.signal})`);
  }
}

async function main() {
  if (args.binary) {
    await smoke("binary", path.resolve(args.binary));
    return;
  }

  const dir = path.resolve(args.npm);
  const host = `plewtus-${process.platform}-${process.arch}`;
  check(fs.existsSync(path.join(dir, host)), `${dir} has no ${host} package`);
  const npm = isWindows ? "npm.cmd" : "npm";
  const opts = { cwd, stdio: ["ignore", "pipe", "inherit"], shell: isWindows, encoding: "utf8" };
  const tarballs = [host, "plewtus"].map((name) => {
    const out = execFileSync(npm, ["pack", path.join(dir, name), "--pack-destination", cwd, "--json"], opts);
    return path.join(cwd, JSON.parse(out)[0].filename);
  });
  fs.writeFileSync(path.join(cwd, "package.json"), JSON.stringify({ name: "plewtus-smoke", private: true }));
  // Only this platform's package is local; the launcher lists every platform
  // as optional, and npm skips the ones that do not fit this machine.
  execFileSync(npm, ["install", "--no-audit", "--no-fund", ...tarballs], { ...opts, stdio: "inherit" });

  await smoke("npm launcher", process.execPath, [path.join(cwd, "node_modules", "plewtus", "plewtus.js")]);
  await smoke("npx", isWindows ? "npx.cmd" : "npx", ["--no-install", "plewtus"], isWindows);
}

try {
  await main();
  console.log("\nsmoke test passed");
} catch (err) {
  console.error(`\nsmoke test FAILED: ${err.message}`);
  process.exitCode = 1;
} finally {
  try {
    fs.rmSync(cwd, { recursive: true, force: true });
  } catch {
    // A slow-to-exit child can hold the directory on Windows.
  }
}
process.exit();
