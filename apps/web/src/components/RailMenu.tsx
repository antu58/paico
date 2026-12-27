import { useEffect, useRef, useState, type ReactNode } from "react";
import { Popover } from "./overlays";

// Hover leaves the editor focused. Explicit activation moves keyboard focus
// into the popover, whose Escape and outside-click handling is shared.
export function RailMenu({label, className, icon, description, title, open, setOpen, children, menuClass}: {
  label: string; className: string; icon: ReactNode; description?: string; title?: string;
  open: boolean; setOpen: (open: boolean) => void; children: ReactNode; menuClass?: string;
}) {
  const anchor = useRef<HTMLButtonElement>(null);
  const timer = useRef<number>(undefined);
  const [activated, activate] = useState(false);
  const cancel = () => window.clearTimeout(timer.current);
  useEffect(() => {
    if (!open) activate(false);
    return cancel;
  }, [open]);
  function enter() {
    cancel();
    if (open) return;
    // A diagonal path to the upper part of the menu can cross the other button.
    if (anchor.current?.closest(".rail-bottom")?.querySelector('[aria-expanded="true"]')) {
      timer.current = window.setTimeout(() => setOpen(true), 120);
    } else setOpen(true);
  }
  function leave() {
    cancel();
    if (open && !activated) timer.current = window.setTimeout(() => setOpen(false), 260);
  }
  return <>
    <button type="button" ref={anchor} className={className} aria-label={label} title={title}
      aria-description={description} aria-expanded={open} onMouseEnter={enter} onMouseLeave={leave}
      onClick={() => {
        cancel();
        activate(!activated);
        setOpen(!activated);
      }}>{icon}</button>
    {open && <Popover anchor={anchor} label={label} className={menuClass} autoFocus={activated}
      close={() => setOpen(false)} onMouseEnter={cancel} onMouseLeave={leave}>
      <div onClickCapture={event => {
        if ((event.target as Element).closest("button")) anchor.current?.focus({preventScroll:true});
      }}>{children}</div>
    </Popover>}
  </>;
}
