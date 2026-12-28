import { useEffect, useState } from "react";

export function useCooldown() {
  const [until, setUntil] = useState(0);
  const [seconds, setSeconds] = useState(0);
  useEffect(() => {
    if (!until) return;
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      const left = until - Date.now();
      setSeconds(Math.max(0, Math.ceil(left / 1000)));
      if (left > 0) timer = setTimeout(tick, Math.min(1000, left));
    };
    tick();
    return () => clearTimeout(timer);
  }, [until]);
  return [seconds, (duration = 60) => {
    setSeconds(duration);
    setUntil(Date.now() + duration * 1000);
  }] as const;
}
