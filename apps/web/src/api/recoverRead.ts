// Only failed, idempotent reads are replayed. The owner cancels on scope change.
export function recoverRead<T>(
  read: (signal: AbortSignal) => Promise<T>,
  accept: (value: T) => void,
  failed: (error: unknown) => void,
) {
  const controller = new AbortController();
  const {signal} = controller;
  let timer: ReturnType<typeof setTimeout> | undefined, delay = 1000;
  function wake() {
    if (timer !== undefined && !document.hidden && navigator.onLine !== false) void run();
  }
  function stop() {
    clearTimeout(timer);
    timer = undefined;
    window.removeEventListener("online", wake);
    window.removeEventListener("focus", wake);
    document.removeEventListener("visibilitychange", wake);
  }
  async function run() {
    stop();
    try {
      const value = await read(signal);
      if (!signal.aborted) accept(value);
    } catch (error) {
      if (signal.aborted) return;
      const status = (error as {status?:number})?.status;
      if (status ? status < 500 && status !== 408 && status !== 429 : !(error instanceof TypeError || status === 0 || error instanceof DOMException && error.name === "TimeoutError")) {
        failed(error);
        return;
      }
      window.addEventListener("online", wake);
      window.addEventListener("focus", wake);
      document.addEventListener("visibilitychange", wake);
      timer = setTimeout(wake, delay);
      delay = Math.min(30000, delay * 2);
    }
  }
  void run();
  return () => { stop(); controller.abort(); };
}
