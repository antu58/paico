// @vitest-environment jsdom
import {afterEach,expect,it,vi} from "vitest";
import {systemZone,watchSystemZone} from "./systemZone";

afterEach(()=>vi.restoreAllMocks());
function zoneFixture() {
  let zone="Asia/Shanghai";
  const original=Intl.DateTimeFormat().resolvedOptions();
  vi.spyOn(Intl.DateTimeFormat.prototype,"resolvedOptions").mockImplementation(()=>({...original,timeZone:zone}));
  return (value:string)=>{zone=value;};
}
it("sends only changed valid system zones, not profile events or unchanged interactions",async()=>{
  const setZone=zoneFixture();
  const profile={user_id:"a",preferred_timezone:"Asia/Shanghai",avatar_url:null,avatar_sha256:null,avatar_updated_at:null};
  const save=vi.fn(async(zone:string)=>{profile.preferred_timezone=zone;});
  const stop=watchSystemZone(()=>profile,save);
  try{
    await Promise.resolve();
    profile.preferred_timezone="Europe/London";
    window.dispatchEvent(new Event("profile.updated"));
    document.dispatchEvent(new Event("pointerdown"));
    expect(save).not.toHaveBeenCalled();
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
    await Promise.resolve();
    window.dispatchEvent(new Event("pageshow"));
    expect(save.mock.calls).toEqual([["Asia/Shanghai"]]);
    for(const invalid of ["","+01:00","Bad/Name"]){
      setZone(invalid);expect(systemZone()).toBeUndefined();
      window.dispatchEvent(new Event("timezonechange"));
    }
    setZone("America/New_York");
    document.dispatchEvent(new Event("pointerdown"));
    expect(save.mock.calls).toEqual([["Asia/Shanghai"],["America/New_York"]]);
  }finally{stop();}
});
it("serializes a changed zone, drops queued writes on logout and retries failed writes on foreground",async()=>{
  const setZone=zoneFixture();
  let release!:()=>void;
  const save=vi.fn((_zone:string)=>new Promise<void>(ok=>{release=ok;})).mockRejectedValueOnce(Error("offline"));
  const stop=watchSystemZone(()=>({user_id:"a",preferred_timezone:null,avatar_url:null,avatar_sha256:null,avatar_updated_at:null}),save);
  await Promise.resolve();await Promise.resolve();await Promise.resolve();
  window.dispatchEvent(new Event("focus"));
  setZone("Asia/Tokyo");window.dispatchEvent(new Event("timezonechange"));
  expect(save.mock.calls).toEqual([["Asia/Shanghai"],["Asia/Shanghai"]]);
  release();await Promise.resolve();
  expect(save).toHaveBeenLastCalledWith("Asia/Tokyo");
  setZone("UTC");window.dispatchEvent(new Event("timezonechange"));
  stop();release();await Promise.resolve();
  window.dispatchEvent(new Event("focus"));
  expect(save).toHaveBeenCalledTimes(3);
});
