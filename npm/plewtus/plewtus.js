#!/usr/bin/env node
// Launcher for the plewtus binary. npm installs the one platform package
// (plewtus-<os>-<cpu>) that matches this machine from optionalDependencies;
// this script finds its binary and runs it with the same arguments.
//
// The child shares this process's stdin, stdout and stderr, so MCP's
// JSON-RPC over stdio passes through untouched: this script never reads or
// writes them. Signals are forwarded to the child, and its exit code (or the
// signal that ended it) becomes this process's.
"use strict";

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

// Node's names, as used in the platform packages' "os" and "cpu" fields.
const SUPPORTED = ["darwin-arm64", "darwin-x64", "linux-arm64", "linux-x64", "win32-x64"];

function binaryPath() {
  const override = process.env.PLEWTUS_BINARY_PATH;
  if (override) return override;

  const platform = `${process.platform}-${process.arch}`;
  const pkg = `plewtus-${platform}`;
  const exe = process.platform === "win32" ? "plewtus.exe" : "plewtus";
  try {
    return require.resolve(`${pkg}/bin/${exe}`);
  } catch {
    // Fall through to the error below.
  }

  const lines = [`plewtus: could not find the package ${pkg}, which holds the binary for this platform.`];
  if (!SUPPORTED.includes(platform)) {
    lines.push(`Prebuilt binaries exist for ${SUPPORTED.join(", ")}; this machine is ${platform}.`);
    lines.push("Build from source instead: https://github.com/7Eshaan/Plewtus#quickstart");
  } else {
    lines.push("It is an optional dependency of plewtus, so it is skipped when optional dependencies are");
    lines.push("turned off (--omit=optional, --no-optional) or the install was copied from another platform.");
    lines.push("Reinstall with optional dependencies, for example: npx -y plewtus@latest version");
  }
  process.stderr.write(lines.join("\n") + "\n");
  process.exit(1);
}

function main() {
  const bin = binaryPath();
  if (process.platform !== "win32") {
    // Package managers that unpack tarballs themselves can drop the mode bits.
    try {
      fs.accessSync(bin, fs.constants.X_OK);
    } catch {
      try {
        fs.chmodSync(bin, 0o755);
      } catch {
        // Spawning will report the real error.
      }
    }
  }

  const child = spawn(bin, process.argv.slice(2), { stdio: "inherit", windowsHide: true });

  const forward = (signal) => {
    if (child.exitCode === null && child.signalCode === null) {
      try {
        child.kill(signal);
      } catch {
        // The child has already gone.
      }
    }
  };
  const signals = ["SIGINT", "SIGTERM", "SIGHUP", "SIGQUIT", "SIGBREAK"].filter(
    (s) => process.platform === "win32" ? s !== "SIGQUIT" && s !== "SIGHUP" : s !== "SIGBREAK",
  );
  for (const s of signals) process.on(s, () => forward(s));

  child.on("error", (err) => {
    process.stderr.write(`plewtus: could not run ${bin}: ${err.message}\n`);
    process.exit(1);
  });

  child.on("exit", (code, signal) => {
    if (signal) {
      // End the same way, so callers see the signal and not an exit code.
      for (const s of signals) process.removeAllListeners(s);
      try {
        process.kill(process.pid, signal);
      } catch {
        // Fall through to an exit code if the signal cannot be raised here.
      }
      process.exit(128 + (require("node:os").constants.signals[signal] || 1));
    }
    process.exit(code ?? 1);
  });
}

main();
