import { sameBuild, type Runner } from "./runner-lifecycle";
import type { Build } from "./app-install";
import type { AppUpdater } from "./app-updater";
import type { UpdateState } from "../../web/src/update-state";

// Bind each install to the same runner connection from download through relaunch.
export class NodeUpdate {
  private connection = "";
  private installing?: string;

  updater?: AppUpdater;
  constructor(private write: (line: string) => void, private running: () => boolean) {}

  private send(update_status: string) {
    if (this.connection) this.write(JSON.stringify({ connection_id:this.connection, update_status }) + "\n");
  }

  receive(line: string, runner: Runner, target: Build) {
    const [,event,connection] = line.split(" ");
    if (!/^[a-f0-9]{32}$/.test(connection)) return;
    if (event === "registered") {
      this.disconnect();
      if (runner.draining || runner.revoked || !runner.socket.writable || !sameBuild(runner.instance,target)) return;
      this.connection = connection;
      if (process.env.PAICO_HEALTH_STAGE && process.env.PAICO_WAIT_NODE === "1") this.send("current");
      return true;
    }
    if (this.connection !== connection) return;
    if (event === "disconnected") this.disconnect();

    if (event === "trigger" && this.updater && this.installing === undefined) {
      const connected = () => this.connection === connection;
      void this.updater.remote(connected).then(result => {
        if (connected() && result !== "installing") this.send(result);
      });
    }
  }

  disconnect() {
    this.connection = "";
  }

  publish({ status, progress }: UpdateState) {
    if (status === "downloading" && progress === 0) this.installing = this.connection;
    if (this.installing === this.connection) {
      if (status === "verifying" || status === "installing" || status === "downloading" && !progress) this.send(status);
      if (status === "error") this.send("failed");
    }
    if (status === "error") this.installing = undefined;
  }

  waitForNode() {
    if (!this.connection && !this.installing && !this.running()) return false;
    if (!this.connection || this.installing !== this.connection) throw Error("disconnected");
    return true;
  }
}
