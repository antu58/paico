import {useSyncExternalStore} from "react";
import {api} from "../api";
import type {Bot} from "../api/models";
import type {Lang} from "../preferences";

type Identity = Pick<Bot,"bot_id"|"host_node_id">;
const idle = () => () => {};

export function usePaiPresence({bot_id,host_node_id}: Partial<Identity>) {
  const sync = api.hosts;
  return useSyncExternalStore(sync?.observe ?? idle,
    () => bot_id && host_node_id ? sync?.paiPresence(bot_id,host_node_id) : undefined, () => undefined);
}

export function PaiStatus({bot,lang,info}: {bot:Identity;lang:Lang;info?:boolean}) {
  const status = usePaiPresence(bot);
  if (!status) return null;
  const zh = lang==="zh";
  const label = status==="offline" ? (zh?"离线":"Offline") : status==="online" ? (zh?"在线":"Online") : (zh?"暂不可用":"Unavailable");
  return <span className={info && status==="offline" ? "pai-offline" : "sr-only"}>{label}</span>;
}
