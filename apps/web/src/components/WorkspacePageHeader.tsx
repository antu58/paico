import { createContext, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";

// Desktop supplies a slot inside the draggable title bar. Browser and mobile
// pages keep the same controls in their own header.
export const PageHeaderHost = createContext<HTMLDivElement | null | undefined>(undefined);

export function WorkspacePageHeader({className, children}: {className: string; children: ReactNode}) {
  const host = useContext(PageHeaderHost);
  if (host === undefined) return <header className={className}>{children}</header>;
  return host && createPortal(<div className={className}>{children}</div>, host);
}
