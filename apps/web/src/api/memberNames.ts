import type { Bot } from "./models";
import type { Lang } from "../preferences";
export function memberDisplayName(bot:Pick<Bot,"kind"|"name">,lang:Lang):string {
  return bot.kind==="secretary"&&(bot.name==="艾拉"||bot.name==="小秘书")?(lang==="zh"?"艾拉":"Ella"):bot.name || (lang==="zh"?"派派":"Pai");
}
