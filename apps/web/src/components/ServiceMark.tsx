import "./service-marks.css";
// Local paths from the approved Pai Engine artwork. See apps/SERVICE-MARKS.md.
export function serviceMark(provider?:string) {
  switch (provider) {
    case "codex":
    case "openai-codex": return "chatgpt";
    case "copilot":
    case "github":
    case "github-copilot": return "github";
    case "gemini":
    case "agy":
    case "google": return "google";
  }
}

export function ServiceMark({provider}:{provider?:string}) {
  const mark=serviceMark(provider);
  return mark ? <i className="service-mark" data-mark={mark} aria-hidden="true"/> : null;
}
