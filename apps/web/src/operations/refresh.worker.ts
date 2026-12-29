import { requestTime, rotate } from "./grant";

// A 404 probe may outlast another tab's exchange. Only a request already
// underway when it completed may use that result. No fixed grace period.
let flight: ReturnType<typeof rotate> | undefined;
let latest: {completed: number; grant: Awaited<ReturnType<typeof rotate>>} | undefined;
self.addEventListener("connect", event => {
  const [port] = (event as MessageEvent).ports;
  port.onmessage = ({data:started}) => {
    if (!flight && latest && started < latest.completed) return port.postMessage(latest.grant);
    flight ??= rotate().then(grant => {
      latest = {completed:requestTime(), grant};
      return grant;
    }).finally(() => { flight = undefined; });
    flight.then(grant => port.postMessage(grant), () => port.postMessage(null));
  };
});
