import { useLayoutEffect, useRef } from "react";

// Reading starts below all controls, independently of where the glass ends.
export function readingTop(view: HTMLElement) {
  return view.previousElementSibling!.getBoundingClientRect().bottom;
}

export function ChatTopEdge() {
  const boundary = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const marker = boundary.current!;
    const pane = marker.parentElement!;
    const measure = () => {
      if (!pane.clientHeight) return;
      const top = pane.getBoundingClientRect().top;
      const height = marker.getBoundingClientRect().top - top;
      const pill = pane.querySelector(".chat-signal > span")?.getBoundingClientRect();
      const fade = pill ? pill.top - top + pill.height / 2 + 6 : height;
      pane.style.setProperty("--chat-top", height + "px");
      pane.style.setProperty("--chat-fade", fade + "px");
    };
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    const observe = () => {
      resize?.disconnect();
      resize?.observe(pane);
      for (let bar = marker.previousElementSibling; bar; bar = bar.previousElementSibling) resize?.observe(bar);
      measure();
    };
    observe();
    const children = new MutationObserver(observe);
    children.observe(pane, { childList: true });
    return () => {
      children.disconnect();
      resize?.disconnect();
      pane.style.removeProperty("--chat-top");
      pane.style.removeProperty("--chat-fade");
    };
  }, []);
  return <div ref={boundary} className="chat-top-boundary" aria-hidden="true">
    <div className="chat-top-edge"><i/><i/><i/><i/></div>
  </div>;
}
