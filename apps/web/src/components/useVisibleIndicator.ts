import { useCallback, useState } from "react";

// Observe only the active sidebar mark.
// The implicit viewport also clips to nested scroll containers.
export function useVisibleIndicator(id?: string) {
  const [visible, setVisible] = useState<string>();
  const observe = useCallback((element: HTMLElement | null) => {
    if (!id || !element || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(([entry]) => {
      setVisible(entry.intersectionRatio > 0 ? id : undefined);
    }, { threshold: 0.001 });
    observer.observe(element);
    return () => {
      observer.disconnect();
      setVisible(current => current === id ? undefined : current);
    };
  }, [id]);
  return { observe, visible: !!id && id === visible };
}
