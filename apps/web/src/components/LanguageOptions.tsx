import { Check } from "lucide-react";
import type { Lang, LanguagePreference } from "../preferences";

const options: readonly LanguagePreference[] = ["system", "zh", "en"];

export function languageLabel(value: LanguagePreference, lang: Lang) {
  return value === "system" ? (lang === "zh" ? "跟随系统" : "System") : value === "zh" ? "简体中文" : "English";
}

export function LanguageOptions({ lang, value, onChange }: {
  lang: Lang;
  value: LanguagePreference;
  onChange: (value: LanguagePreference) => void;
}) {
  return options.map(option => (
    <button key={option} type="button" aria-pressed={value === option} onClick={() => onChange(option)}>
      {languageLabel(option, lang)}{value === option && <Check size={15} />}
    </button>
  ));
}
