import type {UserProfile} from "./models";

export function systemZone() {
  try {
    const zone=Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (!zone || !/^[A-Za-z]/.test(zone)) return;
    new Intl.DateTimeFormat("en",{timeZone:zone});
    return zone;
  } catch { return; }
}

// Browsers without timezonechange detect a change on return or the next interaction.
// Profile updates alone must not cause devices in different zones to fight.
export function watchSystemZone(profile:()=>UserProfile|undefined, save:(zone:string)=>Promise<void>) {
  let active=true, busy=false, last:string|undefined;
  async function check(changedOnly=false) {
    if (!active || document.hidden) return;
    const zone=systemZone();
    if (!zone || (changedOnly && last===zone)) return;
    last=zone;
    if (busy) return;
    const owner=profile();
    if (!owner || owner.preferred_timezone===zone) return;
    busy=true;
    try { await save(zone); }
    catch { /* Retry on the next foreground event. */ }
    finally {
      busy=false;
      if (last!==zone) void check();
    }
  }
  const foreground=()=>void check();
  const interaction=()=>void check(true);
  const events=["focus","pageshow","timezonechange"];
  events.forEach(name=>window.addEventListener(name,foreground));
  document.addEventListener("visibilitychange",foreground);
  document.addEventListener("pointerdown",interaction);
  queueMicrotask(foreground);
  return ()=>{
    active=false;
    events.forEach(name=>window.removeEventListener(name,foreground));
    document.removeEventListener("visibilitychange",foreground);
    document.removeEventListener("pointerdown",interaction);
  };
}
