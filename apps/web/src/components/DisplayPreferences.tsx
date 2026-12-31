import { Check, Search } from "lucide-react";
import { useState } from "react";
import { languages, sizes, themes, type Lang } from "../preferences";
import { languageLabel } from "./LanguageOptions";
import type { SettingsProps } from "./SettingsDialog";
import "./DisplayPreferences.css";

const aliases = {system: "跟随系统 system", zh: "zh Chinese 中文", en: "en 英语 英文"};
export function LanguagePage({lang, language, setLanguage, offline, regionBusy}: SettingsProps) {
  const [query, setQuery] = useState("");
  const label = lang === "zh" ? "搜索语言" : "Search languages";
  const matches = languages.filter(key => (languageLabel(key, lang)+" "+aliases[key]).toLowerCase().includes(query.trim().toLowerCase()));
  return <div className="language-page">
    <label><Search size={18}/><input type="search" aria-label={label} placeholder={label}
      value={query} onChange={e=>setQuery(e.target.value)}/></label>
    {matches.map(key=><button key={key} className="profile-item" disabled={offline || regionBusy}
      aria-pressed={language===key} onClick={()=>{ if (language!==key) setLanguage(key); }}>
      {languageLabel(key,lang)}{language===key && <Check size={18}/>}
    </button>)}
    {!matches.length && <p role="status">{lang==="zh"?"未找到语言":"No languages found"}</p>}
  </div>;
}

function labels(lang: Lang) {
  return lang==="zh"
    ? {system:"跟随系统", light:"浅色", dark:"深色", sizes:["小","标准","大","特大"]}
    : {system:"System", light:"Light", dark:"Dark", sizes:["Small","Standard","Large","Extra large"]};
}

export function appearanceSummary({lang, theme, messageSize}: SettingsProps) {
  const names = labels(lang);
  return names[theme] + (messageSize ? " · "+names.sizes[sizes.indexOf(messageSize[0])] : "");
}

export function AppearancePage({lang, theme, setTheme, messageSize}: SettingsProps) {
  const t = (zh: string, en: string) => lang==="zh" ? zh : en;
  const names = labels(lang);
  const index = messageSize ? sizes.indexOf(messageSize[0]) : 1;
  const resize = (n: number) => messageSize?.[1](sizes[n]);
  const sizeLabel = t("消息字号","Message text size");
  return <div className="appearance-page">
    <div className="message-sample">
      <time>{t("今天","Today")} 16:20</time>
      <p>{t("傍晚去哪儿散步？","Where should we walk tonight?")}</p>
      <p>{t("去河边吧，吹吹晚风。","By the river, for the evening breeze.")}</p>
      <p>{t("从哪儿出发好？","Where should we start?")}</p>
      <p>{t("从老桥沿河走到码头，正好能看日落。","Walk from the old bridge to the pier. We’ll catch the sunset.")}</p>
    </div>
    <div className="display-options">
      <div>{t("外观","Appearance")}<div className="theme-options">
        {themes.map(value=><button key={value} value={value} aria-pressed={theme===value}
          onClick={()=>setTheme(value)}>{names[value]}</button>)}
      </div></div>
      {messageSize && <>
        <div>{sizeLabel}<span>{names.sizes[index]}</span></div>
        <div className="size-options">
          <button aria-label={t("缩小字号","Decrease text size")} disabled={!index} onClick={()=>resize(index-1)}>A</button>
          <input type="range" min={0} max={sizes.length-1} step={1} value={index} aria-label={sizeLabel}
            aria-valuetext={names.sizes[index]} onChange={e=>resize(e.target.valueAsNumber)}/>
          <button aria-label={t("放大字号","Increase text size")} disabled={index===sizes.length-1} onClick={()=>resize(index+1)}>A</button>
        </div>
      </>}
    </div>
    {messageSize && <small>{t("字号仅影响聊天消息。","Text size only affects chat messages.")}</small>}
  </div>;
}
