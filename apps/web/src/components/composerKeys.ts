export function composerPlatform(nav:Navigator & {userAgentData?:{platform?:string}}) {
  return /Mac|iPad|iPhone/i.test(nav.userAgentData?.platform || nav.platform);
}

// Return undefined to leave composition, newlines and focus traversal native.
export function composerKey(e: KeyboardEvent, apple: boolean, replying: boolean, ready: boolean) {
  if (e.isComposing || e.keyCode === 229 || e.shiftKey) return;
  // Chrome does not consistently insert a line break for Control+Return.
  if (apple && e.key === "Enter" && e.ctrlKey && !e.altKey && !e.metaKey) return "newline";
  if (!replying && e.key === "Enter" && !e.altKey && (apple ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey)) return "newline";
  if (!ready) return;
  const count = Number(e.altKey) + Number(e.ctrlKey) + Number(e.metaKey);
  if (e.key === "Tab") return replying && !count ? "queue" : undefined;
  if (e.key !== "Enter") return;
  if (!count) return "send";
  if (replying && count === 1 && (e.altKey || (apple ? e.metaKey : e.ctrlKey))) return "queue";
}
