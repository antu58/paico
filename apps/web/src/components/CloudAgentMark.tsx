import { Terminal } from "lucide-react";
import type { CloudEngine } from "../api/cloudAgents";

const marks = {
  codex: {
    color: "light-dark(#10a37f, #34d399)", stroke: 1.85,
    glyph: <><circle cx="12" cy="12" r="8"/><path d="M9.5 9.5 14.5 14.5M14.5 9.5 9.5 14.5"/></>,
  },
  claude: {
    color: "light-dark(#d97757, #e89275)", stroke: 1.9,
    glyph: <path d="M12 4v16M4 12h16M6.5 6.5l11 11M17.5 6.5l-11 11"/>,
  },
  agy: {
    color: "light-dark(#5e6ad2, #8b96f6)", stroke: 1.9,
    glyph: <><path d="M12 4 4.5 19h15L12 4Z"/><circle cx="12" cy="14" r="1.5" fill="currentColor" stroke="none"/></>,
  },
  zcode: {
    color: "light-dark(#4f86f7, #7ba6ff)", stroke: 2,
    glyph: <path d="M6 7h12L6 17h12"/>,
  },
  gemini: {
    color: "light-dark(#5c7cfa, #8da6ff)", stroke: 1.85,
    glyph: <path d="M12 3c.6 5.2 3.8 8.4 9 9-5.2.6-8.4 3.8-9 9-.6-5.2-3.8-8.4-9-9 5.2-.6 8.4-3.8 9-9Z"/>,
  },
  copilot: {
    color: "light-dark(#6e7681, #9aa2ad)", stroke: 1.85,
    glyph: <><rect x="4" y="8" width="16" height="9" rx="4.5"/><circle cx="9.5" cy="12.5" r="1.2" fill="currentColor" stroke="none"/><circle cx="14.5" cy="12.5" r="1.2" fill="currentColor" stroke="none"/></>,
  },
  cursor: {
    color: "light-dark(#6366f1, #9194f7)", stroke: 1.9,
    glyph: <path d="M5.5 4.5 19 10.5l-6.2 2.2-2.3 6.3-5-14.5Z"/>,
  },
  kimi: {
    color: "light-dark(#0ea5e9, #56c2f5)", stroke: 1.9,
    glyph: <path d="M7 5v14M17 5l-7.5 7L17 19"/>,
  },
};

export function CloudAgentMark({engine}: {engine: CloudEngine}) {
  const mark = Object.hasOwn(marks, engine) ? marks[engine] : undefined;
  return <span className="cloud-agent-mark" aria-hidden="true" style={{color:mark?.color}}>
    {mark ? <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={mark.stroke} strokeLinecap="round" strokeLinejoin="round">
      {mark.glyph}
    </svg> : <Terminal size={15}/>}
  </span>;
}
