import { WebPushClient } from "../src/web.js";

export async function startWebPush(getAccessToken: () => Promise<string>, navigate: (url: string) => void) {
  const client = new WebPushClient({
    baseUrl: "https://api.network-base.example.com/push",
    appId: "skiff",
    deviceId: "web-browser-uuid",
    authTokenProvider: getAccessToken,
    onNavigate: (deepLink) => {
      if (deepLink) navigate(deepLink);
    }
  });
  await client.requestPermission();
  await client.startPresence();
  return client;
}
