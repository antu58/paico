import {expect,it} from "vitest";
import {createModel} from "./model";
import {B,matrix,transform} from "./matrix";
import {writing,typingPath,keyboard,travel} from "./keyboard";
import {armBones,thought,poseRig} from "./rig";
import type {Pose} from "./motion";

const still:Pose={rest:0,t:0,ponder:0,work:0,doze:0,wake:0,flop:0,blink:0,look:0,poke:0,swim:0,
  dragX:0,dragY:0,move:0,workTime:0,thinkTime:0};
const parts=createModel("6068DE",0);
const arms=parts.flatMap(p=>p.arm?[p.arm]:[]);

it("binds two front and two rear arms to the editor mesh, including all eight accessory banks",()=>{
  expect(parts.map(p=>p.kind).sort()).toEqual([0,1,1,1,1,2,2]);
  expect(arms.map(a=>[a.front,a.side].join()).sort()).toEqual(["false,-1","false,1","true,-1","true,1"]);
  for(let i=1;i<=8;i++){
    const look=createModel("FF8811",i);
    expect(look.some(p=>p.kind===i+2)).toBe(true);
    for(const p of look) {
      expect(p.vertices.every(Number.isFinite)).toBe(true);
      expect(p.indices.length%3).toBe(0);
      expect(p.indices.every(v=>v<p.vertices.length/11)).toBe(true);
    }
  }
});

it("restores every original joint, eye and accessory in the saved camera, without a keyboard",()=>{
  const model=createModel("FF8811",6);
  for(const camera of [undefined,{yaw:0,tilt:0}]){
    const drawn=new Set();
    poseRig(model,6,{...still,t:3.1,rest:1,camera},(part,joints,eye)=>{
      drawn.add(part);
      if(eye)expect(eye[1]).toBe(0);
      for(const m of joints){
        // An untilted front camera sees the model's X axis horizontally.
        if(camera){
          const axis=transform(m,transform(B,[1,0,0],0),0);
          axis.forEach((x,i)=>expect(x).toBeCloseTo(i?0:1,6));
        }else m.forEach((x,i)=>expect(x).toBeCloseTo(matrix()[i],6));
      }
    });
    expect(drawn).toEqual(new Set(model));
  }
});

it("keeps sockets fixed through both taps, return and typing, using rigid joint transforms",()=>{
  const identity=matrix();
  for(const t of [0,.85,1.76,2.27,2.52,3.2]) for(const work of [0,.4,1]){
    const pose={...still,t,workTime:t,work,ponder:1-work};
    for(const arm of arms){
      const bones=armBones(arm,identity,pose,thought(t,pose.ponder),writing(pose),identity);
      expect(bones).toHaveLength(16);
      const root=transform(bones[0],arm.bind[0]);
      root.forEach((v,i)=>expect(v).toBeCloseTo(arm.bind[0][i]));
      for(const bone of bones)expect(Math.hypot(...bone.slice(0,3))).toBeCloseTo(1);
    }
  }
  expect(thought(1.76,1).taps).toBeCloseTo(1);
  expect(thought(2.28,1).taps).toBeCloseTo(1);
  expect(thought(2.5,1).blink).toBeCloseTo(1);
});

it("presses alternating real keys, lifts both wrists to check, then nods",()=>{
  const stroke=(workTime:number)=>writing({...still,t:workTime+1,work:1,workTime});
  expect(keyboard.filter(m=>m.key)).toHaveLength(13);
  const hits=[.146,.318,.485,.649,.827,.995,1.156,1.325];
  for(const [i,t] of hits.entries()){
    const hit=stroke(t),next=stroke(t+1.776);
    expect(hit.hands[i%2].pressure*travel).toBeCloseTo(.041);
    expect(hit.hands[1-i%2].pressure).toBe(0);
    expect(hit.hands[1-i%2].high).toBeCloseTo([0,4,7].includes(i)?1:.75);
    expect(next.hands[1-i%2].pressure).toBeCloseTo(1);
    expect(next.rock).toBeCloseTo(-hit.rock);
  }
  expect(stroke(1.54).hands.every(h=>!h.pressure&&!h.fall)).toBe(true);
  expect(stroke(1.54).check).toBeCloseTo(1);
  expect(stroke(1.68).nod).toBeCloseTo(1);
  for(const arm of arms.filter(a=>a.front)){
    const phase=stroke(arm.side<0?.146:.318);
    const tip=typingPath(arm,phase,matrix())(1);
    expect(tip.every(Number.isFinite)).toBe(true);
  }
});

it("swings the bell four times without resizing it or rocking the keyboard, even in side view",()=>{
  const board=keyboard[0],model=createModel("FF8811",1);
  for(const dragX of [-.59,0,.59]){
    let plane:number[]|undefined;
    const rolls:number[]=[];
    for(const workTime of [.212,.549,.886,1.223]){
      const pose={...still,t:workTime+1,workTime,work:1,dragX};
      poseRig(model,1,pose,(part,[m])=>{
        if(part===board){
          const axes=m.filter((_,i)=>i%4!==3);
          plane??=axes;
          expect(axes).toEqual(plane);
        }
        if(part.kind===0){
          for(const i of [0,4,8])expect(Math.hypot(...m.slice(i,i+3))).toBeCloseTo(1,7);
          rolls.push(Math.asin(m[4])*180/Math.PI);
        }
      });
    }
    expect(plane).toBeDefined();
    expect(rolls.map(Math.sign)).toEqual([1,-1,1,-1]);
    const accent=Math.max(...rolls);
    expect(accent).toBeGreaterThan(13);
    expect(accent).toBeLessThan(17);
  }
});
