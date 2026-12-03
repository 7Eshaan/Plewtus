#!/usr/bin/env node
// Publishes the packages staged by stage.mjs: the platform packages first,
// then the plewtus launcher that depends on them. A version already on the
// registry is skipped, so a failed run can be re-run.
//
// In GitHub Actions this uses npm trusted publishing (OIDC; the workflow needs
// `id-token: write` and npm 11.5.1 or later), and npm attaches provenance.
// Locally (the first publish of each package), it uses your `npm login`.
//
// Prerelease versions (1.2.0-rc.1) go to the "next" dist-tag, not "latest".
//
// Usage: node npm/scripts/publish.mjs [--dir npm/dist] [--dry-run]
import { execFileSync, spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const here = path.dirname(fileURLToPath(import.meta.url));
const { values: args } = parseArgs({
  options: {
    dir: { type: "string", default: path.resolve(here, "..", "dist") },
    "dry-run": { type: "boolean", default: false },
  },
});

const npm = process.platform === "win32" ? "npm.cmd" : "npm";
const dir = path.resolve(args.dir);
const launcher = JSON.parse(fs.readFileSync(path.join(dir, "plewtus", "package.json"), "utf8"));
const order = [...Object.keys(launcher.optionalDependencies ?? {}), "plewtus"];
const tag = launcher.version.includes("-") ? "next" : "latest";

function published(name, version) {
  const r = spawnSync(npm, ["view", `${name}@${version}`, "version"], { encoding: "utf8", shell: process.platform === "win32" });
  return r.status === 0 && r.stdout.trim() === version;
}

for (const name of order) {
  const pkgDir = path.join(dir, name);
  const { version } = JSON.parse(fs.readFileSync(path.join(pkgDir, "package.json"), "utf8"));
  if (version !== launcher.version) {
    console.error(`publish: ${name} is ${version}, but plewtus is ${launcher.version}`);
    process.exit(1);
  }
  if (published(name, version)) {
    console.log(`${name}@${version} is already published; skipping`);
    continue;
  }
  const cmd = ["publish", "--access", "public", "--tag", tag];
  if (process.env.GITHUB_ACTIONS === "true") cmd.push("--provenance");
  if (args["dry-run"]) cmd.push("--dry-run");
  console.log(`npm ${cmd.join(" ")}  (${name}@${version})`);
  execFileSync(npm, cmd, { cwd: pkgDir, stdio: "inherit", shell: process.platform === "win32" });
}
