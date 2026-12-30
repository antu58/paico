import {useLayoutEffect, useRef, useState} from "react";
import {basePath} from "../routes";

type Read = (start: number, end: number, signal: AbortSignal) => Promise<{bytes: Uint8Array; type: string}>;
type Fail = (code: string) => void;

// Transfer a pull-driven stream to the worker. Each seek and each HTTP
// request has its own lifetime, bounded by the currently mounted preview.
export async function serveVideo(port: MessagePort, range: string | null, size: number,
  read: Read, fail: Fail, lifetime: AbortSignal) {
  const match = /^bytes=(\d*)-(\d*)$/.exec(range ?? "bytes=0-");
  const start = match?.[1] ? Number(match[1]) : Math.max(0, size - Number(match?.[2]));
  const end = match?.[1] && match[2] ? Math.min(size - 1, Number(match[2])) : size - 1;
  if (!match || start > end) {
    port.postMessage({status:416, headers:{"Content-Range":"bytes */" + size}});
    port.close();
    return;
  }
  const seek = new AbortController();
  const signal = AbortSignal.any([lifetime, seek.signal]);
  port.onmessage = () => seek.abort();
  let offset = start;
  async function next() {
    const last = Math.min(end, offset + 512 * 1024 - 1);
    try {
      signal.throwIfAborted();
      const part = await read(offset, last, signal);
      signal.throwIfAborted();
      offset = last + 1;
      return part;
    } catch (error) {
      if (!signal.aborted) fail((error as Error).message);
      throw Error("INTERRUPTED");
    }
  }
  try {
    const first = await next();
    const body = new ReadableStream({
      start(controller) {
        controller.enqueue(first.bytes);
        if (offset > end) controller.close();
      },
      async pull(controller) {
        controller.enqueue((await next()).bytes);
        if (offset > end) controller.close();
      },
      cancel: () => seek.abort(),
    });
    port.postMessage({body, status:range === null ? 200 : 206, headers:{
      "Content-Type":first.type, "Content-Length":String(end - start + 1),
      "Cache-Control":"private, no-store", "Accept-Ranges":"bytes",
      "X-Content-Type-Options":"nosniff", "Content-Security-Policy":"sandbox",
      ...(range === null ? {} : {"Content-Range":`bytes ${start}-${end}/${size}`}),
    }}, [body]);
  } catch {
    port.postMessage({status:502});
  } finally {
    port.close();
  }
}

export function ResourceVideo({size, read, fail, zh}: {size:number; read:Read; fail:Fail; zh:boolean}) {
  const player = useRef<HTMLVideoElement>(null);
  const [loading, setLoading] = useState(true);
  useLayoutEffect(() => {
    const worker = navigator.serviceWorker;
    if (!worker || !size || size > 512 * 1024 ** 2) {
      fail(size > 512 * 1024 ** 2 ? "TOO_LARGE" : "UNSUPPORTED");
      return;
    }
    const video = player.current!;
    const lifetime = new AbortController();
    const {signal} = lifetime;
    const src = new URL(basePath + "__file_video__/" + crypto.randomUUID(), location.href).href;
    function stop(code: string) {
      if (!signal.aborted) {
        lifetime.abort();
        fail(code);
      }
    }
    worker.addEventListener("message", event => {
      if (event.source === worker.controller && event.data?.video === src && event.ports[0])
        void serveVideo(event.ports[0], event.data.range, size, read, stop, signal);
    }, {signal});
    video.addEventListener("error", () => stop("UNSUPPORTED"), {signal});
    const start = () => {
      if (!signal.aborted && worker.controller && !video.src) video.src = src;
    };
    if (worker.controller) start();
    else {
      worker.addEventListener("controllerchange", start, {signal});
      // Reloading mid-install can miss the one claim made during activation.
      void worker.register(basePath + "sw.js").then(() => worker.ready).then(({active}) => {
        if (signal.aborted) return;
        if (worker.controller) start();
        else active?.postMessage("claim-video");
      }).catch(() => stop("UNSUPPORTED"));
    }
    const timer = setTimeout(() => { if (!video.src) stop("INTERRUPTED"); }, 30000);
    return () => {
      clearTimeout(timer);
      lifetime.abort();
      video.pause();
      video.removeAttribute("src");
      video.load();
    };
  }, [size]);
  return <>
    {loading && <span role="status">{zh ? "读取中…" : "Loading…"}</span>}
    <video ref={player} controls playsInline preload="metadata" controlsList="nodownload noremoteplayback"
      disablePictureInPicture disableRemotePlayback onLoadedMetadata={()=>setLoading(false)}
      onWaiting={()=>setLoading(true)} onCanPlay={()=>setLoading(false)}/>
  </>;
}
