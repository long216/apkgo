declare global {
  interface Window {
    go?: { main: { App: Record<string, (...args: any[]) => Promise<any>> } };
    runtime?: {
      EventsOn: (name: string, cb: (...data: any[]) => void) => () => void;
    };
  }
}
export function call<T>(method: string, ...args: unknown[]): Promise<T> {
  const app = window.go?.main.App;
  if (!app) return Promise.reject(new Error("请通过 Wails 桌面程序打开此界面"));
  return app[method](...args);
}
