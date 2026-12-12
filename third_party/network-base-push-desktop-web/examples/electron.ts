import { ElectronPushClient, type ElectronNotificationHost } from "../src/electron.js";

export function createSkiffDesktopPush(
  host: ElectronNotificationHost,
  getAccessToken: () => Promise<string>,
  navigate: (deepLink: string) => void
) {
  return new ElectronPushClient({
    baseUrl: "https://api.network-base.example.com/push",
    appId: "skiff",
    deviceId: "desktop-machine-uuid",
    authTokenProvider: getAccessToken,
    host,
    onNavigate: (deepLink) => {
      if (deepLink) navigate(deepLink);
    }
  });
}
