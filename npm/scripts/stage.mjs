#!/usr/bin/env node
// Assembles the npm packages for one release into npm/dist/:
//   npm/dist/plewtus/                 the launcher (plewtus.js)
//   npm/dist/plewtus-<os>-<cpu>/      one per platform, holding bin/plewtus[.exe]
//
// The binaries come from either
//   --artifacts <dir>   a GoReleaser dist/ directory (reads artifacts.json), or
//   --release <tag>     the archives attached to a GitHub release, checked
//                       against its checksums.txt (for the first, manual publish).
//
// Options:
//   --version <x.y.z>   package version (default: dist/metadata.json, or the tag)
//   --out <dir>         output directory (default: npm/dist)
//   --allow-missing     stage only the platforms found (a snapshot build of one
//                       platform); the launcher then lists only those.
//
// Usage: node npm/scripts/stage.mjs --artifacts dist
//        node npm/scripts/stage.mjs --release v1.0.0
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const here = path.dirname(fileURLToPath(import.meta.url));
const npmDir = path.resolve(here, "..");
const repoRoot = path.resolve(npmDir, "..");
const REPO = "7Eshaan/Plewtus";

// GoReleaser's GOOS/GOARCH -> Node's process.platform/process.arch.
const PLATFORMS = [
  { goos: "darwin", goarch: "arm64", os: "darwin", cpu: "arm64" },
  { goos: "darwin", goarch: "amd64", os: "darwin", cpu: "x64" },
  { goos: "linux", goarch: "arm64", os: "linux", cpu: "arm64" },
  { goos: "linux", goarch: "amd64", os: "linux", cpu: "x64" },
  { goos: "windows", goarch: "amd64", os: "win32", cpu: "x64" },
];

const { values: args } = parseArgs({
  options: {
    artifacts: { type: "string" },
    release: { type: "string" },
    version: { type: "string" },
    out: { type: "string", default: path.join(npmDir, "dist") },
    "allow-missing": { type: "boolean", default: false },
    // Where release archives are downloaded from (for testing with a local copy).
    "base-url": { type: "string", default: `https://github.com/${REPO}/releases/download` },
  },
});

function fail(message) {
  console.error(`stage: ${message}`);
  process.exit(1);
}

if (!args.artifacts === !args.release) fail("pass exactly one of --artifacts <dir> or --release <tag>");

const template = JSON.parse(fs.readFileSync(path.join(npmDir, "plewtus", "package.json"), "utf8"));

async function binariesFromArtifacts(dir) {
  const artifacts = JSON.parse(fs.readFileSync(path.join(dir, "artifacts.json"), "utf8"));
  let version = args.version;
  if (!version) {
    try {
      version = JSON.parse(fs.readFileSync(path.join(dir, "metadata.json"), "utf8")).version;
    } catch {
      fail("no --version and no metadata.json in " + dir);
    }
  }
  const found = new Map();
  for (const a of artifacts) {
    if (a.type !== "Binary" || a.name.replace(/\.exe$/, "") !== "plewtus") continue;
    const p = PLATFORMS.find((x) => x.goos === a.goos && x.goarch === a.goarch);
    if (p) found.set(p, path.isAbsolute(a.path) ? a.path : path.resolve(repoRoot, a.path));
  }
  return { version, found };
}

async function download(url) {
  const res = await fetch(url, { redirect: "follow" });
  if (!res.ok) fail(`GET ${url}: ${res.status} ${res.statusText}`);
  return Buffer.from(await res.arrayBuffer());
}

async function binariesFromRelease(tag) {
  const version = args.version || tag.replace(/^v/, "");
  const base = `${args["base-url"].replace(/\/$/, "")}/${tag}`;
  const sums = new Map();
  for (const line of (await download(`${base}/checksums.txt`)).toString("utf8").split("\n")) {
    const [sum, name] = line.trim().split(/\s+/);
    if (sum && name) sums.set(name, sum);
  }
  const work = fs.mkdtempSync(path.join(os.tmpdir(), "plewtus-release-"));
  const found = new Map();
  for (const p of PLATFORMS) {
    const ext = p.goos === "windows" ? "zip" : "tar.gz";
    const name = `plewtus_${version}_${p.goos}_${p.goarch}.${ext}`;
    if (!sums.has(name)) {
      if (args["allow-missing"]) continue;
      fail(`${name} is not in the release's checksums.txt`);
    }
    const data = await download(`${base}/${name}`);
    const sum = createHash("sha256").update(data).digest("hex");
    if (sum !== sums.get(name)) fail(`${name}: checksum ${sum} does not match checksums.txt`);
    const dir = path.join(work, `${p.goos}_${p.goarch}`);
    fs.mkdirSync(dir, { recursive: true });
    const archive = path.join(dir, name);
    fs.writeFileSync(archive, data);
    if (ext === "zip") {
      try {
        execFileSync("unzip", ["-q", "-o", archive, "-d", dir]);
      } catch {
        execFileSync("tar", ["-xf", archive, "-C", dir]); // bsdtar (macOS, Windows) reads zip
      }
    } else {
      execFileSync("tar", ["-xzf", archive, "-C", dir]);
    }
    found.set(p, path.join(dir, p.goos === "windows" ? "plewtus.exe" : "plewtus"));
  }
  return { version, found };
}

const { version, found } = args.artifacts
  ? await binariesFromArtifacts(path.resolve(args.artifacts))
  : await binariesFromRelease(args.release);

if (!/^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/.test(version)) fail(`"${version}" is not a release version`);
const missing = PLATFORMS.filter((p) => !found.has(p));
if (missing.length && !args["allow-missing"]) {
  fail(`no binary for ${missing.map((p) => `${p.goos}/${p.goarch}`).join(", ")} (use --allow-missing for a partial build)`);
}
if (found.size === 0) fail("no plewtus binaries found");

const out = path.resolve(args.out);
fs.rmSync(out, { recursive: true, force: true });
fs.mkdirSync(out, { recursive: true });

const license = fs.readFileSync(path.join(repoRoot, "LICENSE"));
const optionalDependencies = {};

for (const [p, src] of found) {
  const name = `plewtus-${p.os}-${p.cpu}`;
  const dir = path.join(out, name);
  const exe = p.os === "win32" ? "plewtus.exe" : "plewtus";
  fs.mkdirSync(path.join(dir, "bin"), { recursive: true });
  fs.copyFileSync(src, path.join(dir, "bin", exe));
  fs.chmodSync(path.join(dir, "bin", exe), 0o755);
  fs.writeFileSync(path.join(dir, "LICENSE"), license);
  fs.writeFileSync(
    path.join(dir, "README.md"),
    `# ${name}\n\nThe \`plewtus\` binary for ${p.os} ${p.cpu}. Install [plewtus](https://www.npmjs.com/package/plewtus) instead; it picks this package on this platform.\n`,
  );
  const pkg = {
    name,
    version,
    description: `The plewtus binary for ${p.os} ${p.cpu}. Install "plewtus" instead.`,
    homepage: template.homepage,
    repository: { ...template.repository, directory: "npm/plewtus" },
    license: template.license,
    os: [p.os],
    cpu: [p.cpu],
    files: [`bin/${exe}`],
    preferUnplugged: true,
  };
  fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify(pkg, null, 2) + "\n");
  optionalDependencies[name] = version;
}

const launcherDir = path.join(out, "plewtus");
fs.mkdirSync(launcherDir, { recursive: true });
fs.copyFileSync(path.join(npmDir, "plewtus", "plewtus.js"), path.join(launcherDir, "plewtus.js"));
fs.chmodSync(path.join(launcherDir, "plewtus.js"), 0o755);
fs.copyFileSync(path.join(npmDir, "plewtus", "README.md"), path.join(launcherDir, "README.md"));
fs.writeFileSync(path.join(launcherDir, "LICENSE"), license);
const sorted = Object.fromEntries(Object.entries(optionalDependencies).sort(([a], [b]) => a.localeCompare(b)));
fs.writeFileSync(
  path.join(launcherDir, "package.json"),
  JSON.stringify({ ...template, version, optionalDependencies: sorted }, null, 2) + "\n",
);

console.log(`Staged plewtus ${version} in ${path.relative(process.cwd(), out) || out}:`);
for (const name of ["plewtus", ...Object.keys(sorted)]) console.log(`  ${name}`);
