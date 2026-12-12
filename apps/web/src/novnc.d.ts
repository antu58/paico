declare module "@novnc/novnc" {
  export default class RFB extends EventTarget {
    constructor(
      target: HTMLElement,
      channel: string | WebSocket,
      options?: { shared?: boolean },
    );
    scaleViewport: boolean;
    background: string;
    disconnect(): void;
    sendCredentials(credentials: {
      username?: string;
      password?: string;
    }): void;
  }
}
