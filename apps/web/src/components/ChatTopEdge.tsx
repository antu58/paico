import { useLayoutEffect, useRef } from "react";

// Anchor history to the readable viewport, even when tabs appear or wrap.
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
      const height = marker.getBoundingClientRect().top - pane.getBoundingClientRect().top;
      pane.style.setProperty("--chat-top", height + "px");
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
    };
  }, []);
  return <div ref={boundary} className="chat-top-boundary" aria-hidden="true">
    <div className="chat-top-edge"><i/><i/><i/><i/></div>
  </div>;
}
