import { randomUUID } from "node:crypto";
import type { AppUpdater } from "./app-updater";
import type { UpdateState } from "../../web/src/update-state";

// Bind each install to the same runner connection from download through drain.
export class NodeUpdate {
  private connection = "";
  private installing?: string;
  private pending?: { id: string; finish: (idle: boolean) => void };
  updater?: AppUpdater;
  constructor(private write: (line: string) => void, private running: () => boolean) {}

  private send(update_status: string, request_id?: string) {
    if (this.connection) this.write(JSON.stringify({ connection_id:this.connection, update_status, request_id }) + "\n");
  }

  receive(line: string) {
    const [,event,connection,id] = line.split(" ");
    if (!/^[a-f0-9]{32}$/.test(connection)) return;
    if (event === "registered") {
      this.disconnect();
      this.connection = connection;
      return true;
    }
    if (this.connection !== connection) return;
    if (event === "disconnected") this.disconnect();
    if (event === "idle" && id && id === this.pending?.id) this.pending.finish(true);
    if (event === "trigger" && this.updater && this.installing === undefined) {
      const connected = () => this.connection === connection;
      void this.updater.remote(connected).then(result => {
        if (connected() && result !== "installing") this.send(result);
      });
    }
  }

  disconnect() {
    this.connection = "";
    this.pending?.finish(false);
  }

  publish({ status, progress }: UpdateState) {
    if (status === "downloading" && progress === 0) this.installing = this.connection;
    if (this.installing === this.connection) {
      if (status === "verifying" || status === "installing" || status === "downloading" && !progress) this.send(status);
      if (status === "error") this.send("failed");
    }
    if (status === "error") this.installing = undefined;
  }

  async drain() {
    if (!this.connection && !this.installing && !this.running()) return false;
    if (!this.connection || this.installing !== this.connection) throw Error("disconnected");
    return new Promise<boolean>((resolve, reject) => {
      const id = randomUUID().replaceAll("-", "");
      const request = () => this.send("draining", id);
      const retry = setInterval(request, 3000);
      const timeout = setTimeout(() => finish(false), 60 * 60_000);
      const finish = (idle: boolean) => {
        clearInterval(retry);
        clearTimeout(timeout);
        this.pending = undefined;
        if (idle) resolve(true); else reject(Error("drain"));
      };
      this.pending = { id, finish };
      request();
    });
  }
}
