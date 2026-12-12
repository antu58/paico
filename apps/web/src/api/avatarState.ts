import type { LiveChat } from "./chatStreams";
import type { Session } from "./models";
import type { AvatarState } from "../components/SoftAvatarRenderer";

export type AvatarStateInput = {
  session?: Pick<Session, "status" | "needs_you" | "active_turn_id">;
  stream?: {turn_id?: string; reply: string; user?: string};
  turn?: Pick<LiveChat, "turn_id" | "firstDeltaAt" | "completedAt" | "endStatus">;
  sending?: boolean;
  working?: boolean;
};

// The transient states use the accepted SSE events, not message timestamps
// or a guessed success when an active turn disappears.
export function avatarState(input: AvatarStateInput, now: number): {state: AvatarState; until?: number} {
  const {session, stream, turn, sending, working} = input;
  const pending = stream?.user !== undefined && !stream.turn_id;
  const active = stream?.turn_id || session?.active_turn_id;
  const matching = turn && (!active || active === turn.turn_id) ? turn : undefined;
  if (pending || (sending && !active && !stream && !matching?.completedAt)) return {state: 1};
  if (matching?.endStatus === "completed" && matching.completedAt !== undefined && now < matching.completedAt + 2500)
    return {state: 5, until: matching.completedAt + 2500};
  if (stream?.reply && !matching?.endStatus) {
    const until = matching?.firstDeltaAt === undefined ? 0 : matching.firstDeltaAt + 1200;
    return now < until ? {state: 4, until} : {state: 3};
  }
  if (session?.needs_you && !active) return {state: 1};
  if (working) return {state: 3};
  if (active && !matching?.endStatus) return {state: 2};
  if (session?.needs_you) return {state: 1};
  if (session?.status === "running" && !matching?.endStatus) return {state: 2};
  return {state: 0};
}
