import { rotate } from "./grant";

// Each connection is one renewal request. Reply only to waiting tabs, never
// broadcast or retain the bearer after this cookie exchange settles.
let flight: ReturnType<typeof rotate> | undefined;
self.addEventListener("connect", event => {
  const [port] = (event as MessageEvent).ports;
  flight ??= rotate().finally(() => { flight = undefined; });
  flight.then(grant => port.postMessage(grant), () => port.postMessage(null));
});
