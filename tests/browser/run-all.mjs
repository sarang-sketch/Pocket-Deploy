// Run all PocketDeploy browser test suites, forwarding an optional executable path to each.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const extraArgs = process.argv.slice(2);
const suites = ["review.mjs", "features.mjs", "fullstack.mjs", "recheck.mjs", "web.mjs"];

for (const suite of suites) {
  console.log(`\n=== Running ${suite} ===`);
  const flags = suite === "recheck.mjs" ? ["--audit"] : [];
  const child = spawn(process.execPath, [join(here, suite), ...flags, ...extraArgs], {
    stdio: "inherit",
    windowsHide: true,
  });
  const [code, signal] = await once(child, "close");
  if (signal) {
    console.error(`${suite} killed by signal ${signal}`);
    process.exit(1);
  }
  if (code !== 0) {
    process.exit(code ?? 1);
  }
}
