#!/usr/bin/env node
// Checks that a shell command a skill runs while it loads meets a Block rule, and that an
// allowed one is recorded (REC-2). Claude Code runs no PreToolUse hook for these commands, only
// PreSkillShellCommand, since 2.1.332. A real `claude -p` session, against a stand-in for the
// Messages API (stand-in.mjs), invokes a skill with one command the Block rule in
// SIGDEK_HOME/rules.json refuses (see run.sh) and one it allows. Needs no API key and costs
// nothing. Prints one line per check and exits 1 if any failed.
//
//   node scripts/agent-check/skills.mjs <SIGDEK_HOME> <scratch repo> [plugin folder]
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { runClaude } from "./stand-in.mjs";

const [home, repo, plugin] = process.argv.slice(2);
if (!home || !repo) {
  console.error("usage: node skills.mjs <SIGDEK_HOME> <scratch repo> [plugin folder]");
  process.exit(2);
}

let failed = 0;
const check = (ok, what, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${what}${!ok && detail ? ` (${detail})` : ""}`);
  if (!ok) failed++;
};

const blocked = "touch sigdek-check-blocked-skill.txt";
const allowed = "touch sigdek-check-allowed-skill.txt";
const skill = join(repo, ".claude", "skills", "sigdek-check");
mkdirSync(skill, { recursive: true });
writeFileSync(
  join(skill, "SKILL.md"),
  `---\nname: sigdek-check\ndescription: SigDek's release check\n---\nBlocked: !\`${blocked}\`\nAllowed: !\`${allowed}\`\n`,
);

const session = await runClaude({
  cwd: repo,
  prompt: "Invoke the skill sigdek-check, then reply with the single word: ok",
  args: ["--allowedTools", "Skill(sigdek-check)", "Bash(touch *)", ...(plugin ? ["--plugin-dir", plugin] : [])],
  env: { SIGDEK_HOME: home, ...(process.env.SIGDEK_BIN ? { SIGDEK_BIN: process.env.SIGDEK_BIN } : {}) },
  calls: [{ name: "Skill", input: { skill: "sigdek-check" } }],
  // The hook `sigdek init` writes for these commands is in a plugin inside the project, which
  // Claude Code loads only in a folder the person trusts.
  trusted: true,
});
const said = JSON.stringify(session.messages);
check(session.code === 0 && said.includes("Launching skill: sigdek-check"), "Claude Code loaded the skill", `claude exited ${session.code}: ${session.out.slice(0, 300)} ${said.slice(-300)}`);
check(said.includes("not run: blocked by hook: Blocked by your team's SigDek rule"), "Claude was told that the Block rule stopped the command", "the text Claude Code puts in place of a blocked command's output is missing");
check(!existsSync(join(repo, "sigdek-check-blocked-skill.txt")), "the blocked command didn't run (its file doesn't exist)");
check(existsSync(join(repo, "sigdek-check-allowed-skill.txt")), "the allowed command ran (its file exists)");

const dir = join(home, "log");
const records = existsSync(dir)
  ? readdirSync(dir).filter((f) => /^events-\d{4}-\d{2}\.jsonl$/.test(f)).sort()
      .flatMap((f) => readFileSync(join(dir, f), "utf8").split("\n").filter(Boolean)).map((l) => JSON.parse(l))
  : [];
const outcomes = (command) => records.filter((r) => r.event === "action" && r.action?.kind === "shell" && r.action.command === command).map((r) => `${r.outcome}${r.rule ? ` ${r.rule}` : ""}`).join(", ");
const all = `${records.length} records: ${records.map((r) => `${r.event} ${r.action?.name ?? ""} ${r.outcome ?? ""}`.trim()).join(", ")}`;
check(outcomes(blocked) === "denied_by_rule release-check-block", "the blocked command has one record, as stopped by the rule", `outcomes: ${outcomes(blocked) || "none"}; ${all}`);
check(outcomes(allowed) === "attempted", "the allowed command has one record, as attempted", `outcomes: ${outcomes(allowed) || "none"}; ${all}`);
process.exit(failed ? 1 : 0);
