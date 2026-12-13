// Vite supplies the trailing slash. Electron uses a relative asset base.
export const basePath = import.meta.env.BASE_URL === "./" ? "/" : import.meta.env.BASE_URL;
export const operationsPath = basePath + "operations/";
export const callbackPath = basePath + "callback";
export const nativeCallback = "/skiff/callback";

export function isOperations(path: string) {
  return path === operationsPath.slice(0, -1) || path.startsWith(operationsPath);
}
