// Publishes the npm packages from the goreleaser archives.
//   node npm/publish.mjs <version> <dist-dir> [--dry-run | --pack <out-dir>]
// There's one package per platform with the binary in it. "branchmem" lists
// them all as optionalDependencies, so npm only installs the one that fits.
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const [version, dist, ...rest] = process.argv.slice(2);
const dryRun = rest.includes("--dry-run");
const packTo = rest.includes("--pack") ? rest[rest.indexOf("--pack") + 1] : "";
if (!version || !dist) {
  console.error("usage: node npm/publish.mjs <version> <dist-dir> [--dry-run]");
  process.exit(1);
}
const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..");
const targets = [
  ["linux", "amd64", "linux", "x64"],
  ["linux", "arm64", "linux", "arm64"],
  ["darwin", "amd64", "darwin", "x64"],
  ["darwin", "arm64", "darwin", "arm64"],
  ["windows", "amd64", "win32", "x64"],
  ["windows", "arm64", "win32", "arm64"],
];

function publish(dir) {
  if (packTo) {
    mkdirSync(packTo, { recursive: true });
    execFileSync("npm", ["pack", "--pack-destination", packTo], { cwd: dir, stdio: "inherit" });
    return;
  }
  const args = ["publish", "--access", "public"];
  if (dryRun) args.push("--dry-run");
  execFileSync("npm", args, { cwd: dir, stdio: "inherit" });
}

const work = mkdtempSync(join(tmpdir(), "branchmem-npm-"));
const optional = {};
for (const [goos, goarch, os, cpu] of targets) {
  const name = `branchmem-${os}-${cpu}`;
  const ext = goos === "windows" ? "zip" : "tar.gz";
  const archive = join(dist, `branchmem_${goos}_${goarch}.${ext}`);
  if (!existsSync(archive)) throw new Error(`missing ${archive}`);
  const dir = join(work, name);
  mkdirSync(join(dir, "bin"), { recursive: true });
  if (ext === "zip") execFileSync("unzip", ["-q", "-o", archive, "-d", join(dir, "bin")]);
  else execFileSync("tar", ["-xzf", archive, "-C", join(dir, "bin")]);
  writeFileSync(
    join(dir, "package.json"),
    JSON.stringify(
      {
        name,
        version,
        description: `The ${os}-${cpu} binary for branchmem.`,
        license: "MIT",
        repository: { type: "git", url: "git+https://github.com/blackmammoth/branchmem.git" },
        os: [os],
        cpu: [cpu],
        files: ["bin/bm", "bin/bm.exe"], // run.js starts bm for both command names
      },
      null,
      2
    )
  );
  publish(dir);
  optional[name] = version;
}

const main = join(work, "branchmem");
cpSync(join(here, "branchmem"), main, { recursive: true });
cpSync(join(root, "README.md"), join(main, "README.md"));
cpSync(join(root, "LICENSE"), join(main, "LICENSE"));
const pkg = JSON.parse(readFileSync(join(main, "package.json"), "utf8"));
pkg.version = version;
pkg.optionalDependencies = optional;
writeFileSync(join(main, "package.json"), JSON.stringify(pkg, null, 2) + "\n");
publish(main);
