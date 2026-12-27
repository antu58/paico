import type {HostSync} from "./hostSync";
import type {HostExtensions} from "../components/HostExtensions";

const registered: HostExtensions["registered"] = Object.freeze({});
export const seatSubscription = registered?.["seat.subscription"];
export const hostExtensions = (sync: HostSync): HostExtensions => ({sync, registered});
