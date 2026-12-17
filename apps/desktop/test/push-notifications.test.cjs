const assert=require("node:assert/strict");
const {test}=require("node:test");
const {NativePushNotices,validatePushNotice}=require("../dist/push-notifications");
test("native notification click navigates only to an allowed Skiff link and logout closes pending notices",()=>{
  const instances=[], opened=[];
  const notes=new NativePushNotices(()=>{
    const listeners=new Map();
    const native={on:(event,fn)=>listeners.set(event,fn),show(){this.shown=true},close(){this.closed=true},click(){listeners.get("click")?.()}};
    instances.push(native);return native;
  },link=>opened.push(link));
  const deepLink="skiff://bot/bot1/session/session1";
  notes.notify({title:"PaiCo",body:"Reply",deepLink});
  assert.equal(instances[0].shown,true);instances[0].click();assert.deepEqual(opened,[deepLink]);
  notes.notify({title:"PaiCo",body:"Reply",deepLink:"skiff://home"});
  notes.notify({title:"PaiCo",body:"Decision",deepLink,activityId:"one"});
  notes.notify({title:"PaiCo",body:"Decision",deepLink,activityId:"two"});
  const notice={title:"PaiCo",body:"Decision",deepLink,noticeId:"a".repeat(32)};
  notes.notify(notice); notes.notify(notice);
  assert.equal(instances.length,5);
  assert.throws(()=>notes.notify({...notice,noticeId:"untrusted"}));
  notes.clear("one");
  assert.equal(instances[2].closed,true);assert.equal(instances[3].closed,undefined);
  instances[2].click();assert.deepEqual(opened,[deepLink]);
  notes.clear();assert.equal(instances[1].closed,true);instances[1].click();assert.deepEqual(opened,[deepLink]);
  assert.throws(()=>validatePushNotice({title:"PaiCo",body:"Reply",deepLink:"https://example.test"}));
});
