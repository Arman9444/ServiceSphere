// Copies static assets next to the standalone server (Next does not do this itself).
// Runs automatically after `npm run build` (postbuild).
import { cpSync, existsSync } from "node:fs";

const out = ".next/standalone";
if (!existsSync(out)) {
  console.log("[prepare-standalone] no standalone output; skipping");
  process.exit(0);
}
cpSync(".next/static", `${out}/.next/static`, { recursive: true });
if (existsSync("public")) cpSync("public", `${out}/public`, { recursive: true });
console.log("[prepare-standalone] copied .next/static and public into .next/standalone");
