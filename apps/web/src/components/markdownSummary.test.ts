import { expect, it } from "vitest";
import { markdownSummary } from "./markdownSummary";

it("cleans a compact device receipt without changing paths or code text", () => {
  const receipt = "已在 `/tmp/workspace` 创建 [paico-mac-agy-check.md](file:///tmp/workspace/paico-mac-agy-check.md)。实际读回与校验结果如下： - **读回内容**： `PaiCo Mac 530\\n` - **字节数**： 14 字节";
  expect(markdownSummary(receipt)).toBe("已在 /tmp/workspace 创建 paico-mac-agy-check.md。实际读回与校验结果如下： 读回内容： PaiCo Mac 530\\n 字节数： 14 字节");
  const plain = "my_var_name /tmp/paico-mac-agy-check.md 10 - 2";
  expect(markdownSummary(plain)).toBe(plain);
});

it("keeps labels and code literals while flattening Markdown blocks", () => {
  const source = "# 结果\n> **粗体** __强调__ *斜体* _文本_ ~~旧版~~\n\n- [x] ![截图](https://example.test/s.png) ![](http://example.test/empty.png)\n* [文档](http://example.test/docs)\n+ `my_var_name`\n1. 完成\n\n```sh\necho **literal**\n```";
  expect(markdownSummary(source)).toBe("结果 粗体 强调 斜体 文本 旧版 截图 文档 my_var_name 完成 echo **literal**");
  expect(markdownSummary("运行 ```sh echo **literal** ``` 结束")).toBe("运行 echo **literal** 结束");
  expect(markdownSummary("`flags - **literal**: x`  10 - 2")).toBe("flags - **literal**: x 10 - 2");
});

it("removes table separators and bare local links from activity details", () => {
  const source = "### 交接\n- **检查** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\nfile:///fixture";
  expect(markdownSummary(source)).toBe("交接 检查 文档 平台 状态 桌面 通过");
});
