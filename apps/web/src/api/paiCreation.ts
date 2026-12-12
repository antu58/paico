import type { Lang } from "../preferences";

const instructions: Record<Lang, string> = {
  zh: "请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\n",
  en: "Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\n",
};

export function paiCreationMessage(description: string, lang: Lang) {
  return instructions[lang] + description.trim();
}

// Preview recognizes the same ordinary chat message that the live UI sends.
export function parsePaiCreationMessage(content: string) {
  for (const lang of ["zh", "en"] as const) {
    if (!content.startsWith(instructions[lang])) continue;
    const description = content.slice(instructions[lang].length).trim();
    if (description) return {lang, description};
  }
}
