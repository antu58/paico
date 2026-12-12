import { appIconURL } from "../app-icon";
import type { ResolvedTheme } from "../preferences";

export function AppIcon({ theme }: { theme: ResolvedTheme }) {
  return <img className="app-icon" src={appIconURL(theme)} alt="" draggable={false} />;
}
