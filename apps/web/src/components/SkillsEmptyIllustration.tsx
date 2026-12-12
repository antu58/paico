import type { Lang } from "../preferences";

export function SkillsEmptyIllustration({lang}:{lang:Lang}) {
  return <div className="library-list-empty"><svg width="100" height="84" viewBox="0 0 100 84" fill="none" aria-hidden="true">
    <rect x="13" y="12" width="74" height="60" rx="10" stroke="currentColor" strokeOpacity=".28" strokeDasharray="3 4"/>
    <rect x="23" y="22" width="54" height="40" rx="8" fill="var(--surface)" stroke="var(--line-strong)"/>
    <g stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round"><path d="m50 28 13 7.5v15L50 58l-13-7.5v-15L50 28Z"/><path d="m37 35.5 13 7.6 13-7.6M50 43v15M43 32l13 7.5" strokeOpacity=".7"/></g>
    <path d="M12 42H5m90 0h-7M50 5v7m0 60v7" stroke="currentColor" strokeOpacity=".35" strokeLinecap="round"/><circle cx="13" cy="12" r="2" fill="var(--line-strong)"/><circle cx="87" cy="72" r="2" fill="var(--line-strong)"/>
  </svg><span>{lang==="zh"?"暂无技能":"No skills"}</span></div>;
}
