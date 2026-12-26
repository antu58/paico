// @vitest-environment jsdom
import {afterEach,expect,it,vi} from "vitest";
vi.mock("./auth",()=>({gateway:"https://invalid.test"}));
afterEach(()=>{
 vi.useRealTimers();
 vi.resetModules();
 vi.unstubAllGlobals();
 vi.unstubAllEnvs();
});
it("requires explicit configuration", async()=>{
 const send=vi.fn();
 vi.stubGlobal("fetch",send);
 vi.stubEnv("VITE_ANONYMOUS_HEALTH","");
 const api=await import("./health");
 api.consent(true);api.report("fast");
 expect(send).not.toHaveBeenCalled();
});
it("fails closed, strips context and cancels without retries",async()=>{
 vi.stubEnv("VITE_ANONYMOUS_HEALTH","1");
 const data=new Map();vi.stubGlobal("localStorage",{getItem:data.get.bind(data),setItem:data.set.bind(data)});
 const {report,consent}=await import("./health");
 const send=vi.fn().mockRejectedValue(new Error("SENSITIVE"));
 vi.stubGlobal("fetch",send);
 report("fast");
 expect(send).not.toHaveBeenCalled();
 consent(true);
 report("SENSITIVE" as never);
 report("fast");
 expect(send).toHaveBeenCalledTimes(1);
 const options=send.mock.calls[0][1];
 expect(options.body).toMatch(/^1\.web\.\d+\.[a-f0-9]{32}\.fast$/);
 expect(options.credentials).toBe("omit");
 consent(false);
 expect(options.signal.aborted).toBe(true);
 report("fast");
 await Promise.resolve();
 expect(send).toHaveBeenCalledTimes(1);
 vi.unstubAllGlobals();
});
it("drops canceled clocks and counts a live deadline only once",async()=>{
 vi.stubEnv("VITE_ANONYMOUS_HEALTH","1");
 vi.useFakeTimers();
 const data=new Map();
 vi.stubGlobal("localStorage",{getItem:data.get.bind(data),setItem:data.set.bind(data)});
 vi.stubGlobal("fetch",vi.fn().mockResolvedValue({}));
 const {observe,consent}=await import("./health");
 consent(true);
 const clock={since:performance.now()};
 observe(undefined,clock);
 consent(false);
 vi.advanceTimersByTime(31000);
 expect(fetch).not.toHaveBeenCalled();
 consent(true);
 const second={since:performance.now()};
 observe(undefined,second);
 vi.advanceTimersByTime(31000);
 observe(second,undefined,true);
 expect(fetch).toHaveBeenCalledTimes(1);
 expect(vi.mocked(fetch).mock.calls[0][1]?.body).toMatch(/\.timeout$/);
 consent(false);

});
