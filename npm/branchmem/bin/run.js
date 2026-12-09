#!/usr/bin/env node
// Finds the bm binary in the platform package npm picked and runs it.
"use strict";
const { spawnSync } = require("child_process");

const pkg = `@blackmammoth/branchmem-${process.platform}-${process.arch}`;
const exe = process.platform === "win32" ? "bm.exe" : "bm";
let bin;
try {
  bin = require.resolve(`${pkg}/bin/${exe}`);
} catch {
  console.error(
    `✗ branchmem has no build for ${process.platform}-${process.arch}, or it wasn't installed.\n` +
      "  Reinstall without --no-optional, or download a binary from\n" +
      "  https://github.com/blackmammoth/branchmem/releases"
  );
  process.exit(1);
}
const r = spawnSync(bin, process.argv.slice(2), { stdio: "inherit" });
if (r.error) {
  console.error("✗ " + r.error.message);
  process.exit(1);
}
process.exit(r.status === null ? 1 : r.status);
