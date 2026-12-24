import { lstatSync, readdirSync, rmSync } from "node:fs";
import { join } from "node:path";

// Remove only retired app-owned credentials, never user-installed profiles.
function directory(path: string): boolean {
  try {
    return lstatSync(path).isDirectory();
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return false;
    throw error;
  }
}

export function removeRetiredDefaultAgentFiles(userData: string) {
  if (!directory(userData)) return;
  for (const entry of readdirSync(userData, { withFileTypes: true })) {
    if (
      /^default-agent-[a-f0-9]{32}\.enc$/.test(entry.name) &&
      !entry.isDirectory()
    ) {
      rmSync(join(userData, entry.name), { force: true });
    }
  }
  const stateRoot = join(userData, "node-state");
  if (!directory(stateRoot)) return; // do not traverse a symlink
  for (const entry of readdirSync(stateRoot, { withFileTypes: true })) {
    if (entry.isDirectory() && /^[a-f0-9]{32}$/.test(entry.name)) {
      rmSync(join(stateRoot, entry.name, "builtin-pi"), {
        recursive: true,
        force: true,
      });
    }
  }
}

export function runnerEnvironment(
  base: NodeJS.ProcessEnv, home: string,
): NodeJS.ProcessEnv {
  const clean = Object.fromEntries(
    Object.entries(base).filter(
      ([key]) =>
        !key.startsWith("SKIFF_DEFAULT_PI_") &&
        key !== "SKIFF_LLM_TOKEN" &&
        !/^(PAICO_MANAGED_HOME|CODEX_HOME|CLAUDE_CONFIG_DIR|SKIFF_TOKEN|OPENAI_API_KEY|ANTHROPIC_API_KEY|GEMINI_API_KEY|GOOGLE_API_KEY|KIMI_API_KEY|DEEPSEEK_API_KEY|DASHSCOPE_API_KEY|OPENCODE_API_KEY|PI_CODING_AGENT_DIR|QWEN_HOME|KIMI_CODE_HOME)$/i.test(key),
    ),
  );
  return {...clean, PAICO_MANAGED_HOME:home, CODEX_HOME:join(home,".codex"), CLAUDE_CONFIG_DIR:join(home,".claude")};
}
