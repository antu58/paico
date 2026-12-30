export type MediaGeneration = {created?:string; through?:number};
export type MediaCopy = MediaGeneration & {
  key:string; session:string; source?:string; grants?:string[]; type:string; size:number;
};
export type MediaMark = MediaGeneration & {position:number};
export type MediaIndex = {
  copies:MediaCopy[];
  positions:[string,MediaMark][];
  time:number;
};
export interface MediaBridge {
  open(server:string,owner:string):Promise<{id:string;index:MediaIndex}>;
  read(id:string,key:string):Promise<Uint8Array|null>;
  save(id:string,index:MediaIndex,bytes?:Uint8Array):Promise<void>;
  forget():Promise<void>;
}
