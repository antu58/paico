// A browser return often delivers visibilitychange and focus together. Replace
// the suspended GET (never the login POST) and keep only one scheduled read.
export function loginPoll(lifetime: AbortSignal, read: (signal: AbortSignal) => void, onResume: () => boolean) {
  let timer: ReturnType<typeof setTimeout>;
  let request: AbortController | undefined;
  function schedule(delay: number) {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (lifetime.aborted || document.hidden) return;
      request = new AbortController();
      read(request.signal);
    }, delay);
  }
  function resume() {
    request?.abort();
    clearTimeout(timer);
    if (onResume() && !document.hidden) schedule(0);
  }
  window.addEventListener("focus", resume);
  document.addEventListener("visibilitychange", resume);
  lifetime.addEventListener("abort", () => {
    clearTimeout(timer);
    request?.abort();
    window.removeEventListener("focus", resume);
    document.removeEventListener("visibilitychange", resume);
  }, {once:true});
  return {schedule, resume};
}
