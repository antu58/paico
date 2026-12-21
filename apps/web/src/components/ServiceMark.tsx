// Local paths from the approved Pai Engine artwork. See apps/SERVICE-MARKS.md.
export function serviceMark(provider?:string) {
  switch (provider) {
    case "openai-codex": return "chatgpt";
    case "github":
    case "github-copilot": return "github";
    case "google": return "google";
  }
}

export function ServiceMark({provider}:{provider?:string}) {
  const mark=serviceMark(provider);
  return mark ? <i className="service-mark" data-mark={mark} aria-hidden="true"/> : null;
}
