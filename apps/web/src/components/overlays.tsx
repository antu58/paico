import {
  type ReactNode,
  createContext,
  useContext,
  type FormEventHandler,
  type RefObject,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";

// Native modal dialogs occupy the browser top layer, above all document
// stacking contexts. The explicit stack owns scroll locking and rejects
// stale cancellation events, while the browser handles inertness and focus.
const stack: HTMLDialogElement[] = [];
const dialogListeners = new Set<() => void>();
export function topDialog() {
  return stack.at(-1);
}
// A native modal makes everything outside it inert, even a body popover.
// Keep the caller-owned portal interactive by moving it synchronously into
// the live focus scope, including before a departing dialog is removed.
export function mountFloatingLayer(surface: HTMLElement, onMove: () => void) {
  function place() {
    const dialog = topDialog();
    const target = dialog?.open && dialog.isConnected ? dialog : document.body;
    if (surface.parentElement === target) return;
    target.append(surface);
    onMove();
  }
  dialogListeners.add(place);
  place();
  return () => {
    dialogListeners.delete(place);
    surface.remove();
  };
}

export function registerDialog(dialog: HTMLDialogElement) {
  stack.push(dialog);
  document.documentElement.dataset.modalOpen = "true";
  dialogListeners.forEach(listener => listener());
  return () => {
    const index = stack.indexOf(dialog);
    if (index !== -1) stack.splice(index, 1);
    if (!stack.length) delete document.documentElement.dataset.modalOpen;
    dialogListeners.forEach(listener => listener());
  };
}

type SurfaceProps = {
  cancel?: () => void;
  children: ReactNode;
  close: () => void;
  className: string;
  label?: string;
  labelledBy?: string;
  dismissible?: boolean;
  surfaceRef?: RefObject<HTMLDialogElement | null>;
};

export function DialogSurface({
  cancel,
  children,
  close,
  className,
  label,
  labelledBy,
  dismissible = true,
  surfaceRef,
}: SurfaceProps) {
  const localRef = useRef<HTMLDialogElement>(null);
  const ref = surfaceRef ?? localRef;
  const pointer = useRef<number | null>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const previous = document.activeElement;
    dialog.showModal();
    const unregister = registerDialog(dialog);
    return () => {
      const wasTop = topDialog() === dialog;
      unregister();
      if (dialog.open) dialog.close();
      // Native close ordinarily restores the opener; also cover removal
      // during React commits and nested dialogs whose opener survives.
      const next = topDialog();
      if (
        wasTop &&
        previous instanceof HTMLElement &&
        previous.isConnected &&
        (!next || next.contains(previous))
      ) {
        previous.focus({ preventScroll: true });
      }
    };
  }, []);
  const requestClose = () => {
    if (dismissible && topDialog() === ref.current) close();
  };
  const onBackdrop = (event: React.PointerEvent<HTMLDialogElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    return (
      event.target === event.currentTarget &&
      (event.clientX < rect.left ||
        event.clientX >= rect.right ||
        event.clientY < rect.top ||
        event.clientY >= rect.bottom)
    );
  };
  return createPortal(
    <dialog
      ref={ref}
      className={"dialog-surface " + className}
      closedby={dismissible || cancel ? undefined : "none"}
      aria-label={label}
      aria-labelledby={labelledBy}
      aria-modal="true"
      onKeyDown={cancel && (event=>{
        if(event.key!=="Escape" || event.nativeEvent.isComposing || event.defaultPrevented || topDialog()!==ref.current)return;
        event.preventDefault();
        event.stopPropagation();
        if(!event.repeat)cancel();
      })}
      onCancel={(event) => {
        event.preventDefault();
        event.stopPropagation();
        if(cancel && topDialog()===ref.current)cancel();
        else requestClose();
      }}
      onPointerDown={(event) => {
        pointer.current =
          event.button === 0 && onBackdrop(event) ? event.pointerId : null;
      }}
      onPointerCancel={() => {
        pointer.current = null;
      }}
      onPointerUp={(event) => {
        if (pointer.current === event.pointerId && onBackdrop(event))
          requestClose();
        pointer.current = null;
      }}
      // A portal retains React ancestry. Prevent an inner dialog form from
      // submitting an enclosing form in the drawer or underlying page.
      onSubmit={(event) => event.stopPropagation()}
    >
      {children}
    </dialog>,
    document.body,
  );
}

const FooterContext = createContext<HTMLElement | null>(null);

// Question cards also render inline. Only when used inside a modal do their
// action controls move to the pinned footer.
export function DialogActions({ children }: { children: ReactNode }) {
  const footer = useContext(FooterContext);
  const actions = <div className="actions justify-end">{children}</div>;
  return footer ? createPortal(actions, footer) : actions;
}

export function Modal({
  title,
  cancel,
  back,
  children,
  close,
  footer,
  onSubmit,
  dismissible = true,
  explicitClose = false,
  closeLabel = "关闭",
  className = "",
}: {
  title: ReactNode;
  cancel?: () => void;
  back?: ReactNode;
  children: ReactNode;
  close: () => void;
  footer?: ReactNode;
  onSubmit?: FormEventHandler<HTMLFormElement>;
  dismissible?: boolean;
  explicitClose?: boolean;
  closeLabel?: string;
  className?: string;
}) {
  const titleId = useId();
  const [footerHost, setFooterHost] = useState<HTMLElement | null>(null);
  const content = (
    <>
      <div className="modal-body">
        <FooterContext.Provider value={footerHost}>
          {children}
        </FooterContext.Provider>
      </div>
      <footer className="modal-footer" ref={setFooterHost}>
        {footer}
      </footer>
    </>
  );
  return (
    <DialogSurface
      className={"modal"+(className?" "+className:"")}
      labelledBy={titleId}
      close={close}
      cancel={explicitClose ? undefined : cancel}
      dismissible={dismissible && !explicitClose}
    >
      <header className="modal-title">
        {back}
        <h2 id={titleId}>{title}</h2>
        <button
          type="button"
          className="icon-button"
          aria-label={closeLabel}
          title={closeLabel}
          disabled={!dismissible}
          onClick={close}
        >
          <X size={18} />
        </button>
      </header>
      {onSubmit ? (
        <form className="modal-form" onSubmit={onSubmit}>
          {content}
        </form>
      ) : (
        content
      )}
    </DialogSurface>
  );
}

export function Drawer({
  label,
  side,
  wide=false,
  children,
  close,
}: {
  label: string;
  side: "left" | "right";
  wide?: boolean;
  children: ReactNode;
  close: () => void;
}) {
  return (
    <DialogSurface
      className={"drawer drawer-" + side+(wide?" drawer-wide":"")}
      label={label}
      close={close}
    >
      {children}
    </DialogSurface>
  );
}

// Keep the web member drawer in the native top layer until its exit
// animation finishes. Other drawers retain their existing behavior.
export function WebMemberDrawer({ open, label, close, children }: {
  open: boolean;
  label: string;
  close: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const [present, setPresent] = useState(open);
  useLayoutEffect(() => {
    if (open) {
      setPresent(true);
      return;
    }
    if (!present) return;
    // Finish blur-based profile edits before removing the focused field
    // (especially when Escape closes the drawer from an input).
    const focused = document.activeElement;
    if (focused instanceof HTMLElement && ref.current?.contains(focused)) focused.blur();
    const animations = ref.current?.getAnimations?.() ?? [];
    if (!animations.length) {
      setPresent(false);
      return;
    }
    let current = true;
    void Promise.allSettled(animations.map(animation => animation.finished)).then(() => {
      if (current) setPresent(false);
    });
    return () => { current = false; };
  }, [open, present]);
  if (!present) return null;
  return (
    <DialogSurface
      surfaceRef={ref}
      className={"drawer drawer-right web-member-drawer" + (open ? "" : " closing")}
      label={label}
      close={close}
      dismissible={open}
    >
      {children}
    </DialogSurface>
  );
}

export function useMediaQuery(query: string) {
  const [matches, setMatches] = useState(
    () => window.matchMedia(query).matches,
  );
  useEffect(() => {
    const media = window.matchMedia(query);
    const update = () => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);
  return matches;
}

type Rect = { left: number; right: number; top: number; bottom: number };
export function placePopover(
  anchor: Rect,
  menu: { width: number; height: number },
  viewport: { width: number; height: number },
  inset = 8,
  gap = 4,
) {
  const width = Math.min(menu.width, Math.max(0, viewport.width - inset * 2));
  const height = Math.min(
    menu.height,
    Math.max(0, viewport.height - inset * 2),
  );
  const right = anchor.right + gap;
  const left =
    right + width <= viewport.width - inset ? right : anchor.left - gap - width;
  return {
    left: Math.max(inset, Math.min(left, viewport.width - inset - width)),
    top: Math.max(
      inset,
      Math.min(anchor.bottom - height, viewport.height - inset - height),
    ),
  };
}

export function Popover({
  anchor,
  children,
  close,
  label,
  autoFocus = true,
  className = "",
  onMouseEnter,
  onMouseLeave,
  placement = "side",
  role = "region",
}: {
  anchor: RefObject<HTMLElement | null>;
  children: ReactNode;
  close: () => void;
  label: string;
  autoFocus?: boolean;
  className?: string;
  onMouseEnter?: () => void;
  onMouseLeave?: () => void;
  placement?: "side" | "below" | "below-start" | "above" | "above-center";
  role?: "region" | "tooltip";
}) {
  const ref = useRef<HTMLDivElement>(null);
  const closeRef = useRef(close);
  closeRef.current = close;
  useLayoutEffect(() => {
    const trigger = anchor.current;
    const element = ref.current;
    if (!trigger || !element) return;
    const update = () => {
      const bounds = trigger.getBoundingClientRect();
      const position = placePopover(
        bounds,
        { width: element.offsetWidth, height: element.offsetHeight },
        {
          width: document.documentElement.clientWidth,
          height: document.documentElement.clientHeight,
        },
      );
      if (placement !== "side") {
        const inset = 8;
        const width = document.documentElement.clientWidth;
        const height = document.documentElement.clientHeight;
        const left = placement === "above-center"
          ? bounds.left + (bounds.width - element.offsetWidth) / 2
          : placement === "below-start" ? bounds.left : bounds.right - element.offsetWidth;
        position.left = Math.max(inset, Math.min(left, width - element.offsetWidth - inset));
        const below = bounds.bottom + 6;
        const above = bounds.top - element.offsetHeight - 6;
        const maxTop = height - element.offsetHeight - inset;
        // Keep the trigger exposed when a short viewport cannot fit a
        // below-anchored menu. Clamping alone can cover the trigger and
        // turn the second click into an unintended menu action.
        const preferred = placement === "below" || placement === "below-start"
          ? (below > maxTop && above >= inset ? above : below) : above;
        position.top = Math.max(inset, Math.min(preferred, maxTop));
      }
      element.style.setProperty("--popover-left", position.left + "px");
      element.style.setProperty("--popover-top", position.top + "px");
    };
    update();
    const observer = new ResizeObserver(update);
    observer.observe(element);
    observer.observe(trigger);
    window.addEventListener("resize", update);
    document.addEventListener("scroll", update, true);
    const outside = (event: PointerEvent) => {
      if (
        !trigger.contains(event.target as Node) &&
        !element.contains(event.target as Node)
      )
        closeRef.current();
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || (topDialog() && !topDialog()?.contains(element))) return;
      event.preventDefault();
      closeRef.current();
      trigger.focus();
    };
    const focusOutside = (event: FocusEvent) => {
      if (
        !trigger.contains(event.target as Node) &&
        !element.contains(event.target as Node)
      )
        closeRef.current();
    };
    document.addEventListener("focusin", focusOutside);
    document.addEventListener("pointerdown", outside);
    document.addEventListener("keydown", escape);
    if (autoFocus) element
      .querySelector<HTMLElement>("button")
      ?.focus({ preventScroll: true });
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", update);
      document.removeEventListener("scroll", update, true);
      document.removeEventListener("focusin", focusOutside);
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("keydown", escape);
    };
  }, [anchor,autoFocus,placement]);
  return createPortal(
    <div className={"popover account-menu "+className} ref={ref} role={role} aria-label={label} onMouseEnter={onMouseEnter} onMouseLeave={onMouseLeave}>
      {children}
    </div>,
    anchor.current?.closest("dialog") ?? document.body,
  );
}
