package com.paico.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

class MarkdownSummaryTest {
    @Test fun referencesNeverShowRawMarkdown() {
        val raw = "### Failure\n[file](file:///fixture)\n| value |"
        val device = HandoffCard("id", "receipt", "T-136", "task", "Mac", "Ella", "device", "pai",
            "source", raw, raw, "", 2, "done", null, "running", null, null, false)
        assertEquals(true, device.isReference)
        assertEquals(null, device.executionLabel(false))
        val max = device.copy(model = "gpt-6.3-astra", thinking = "max")
        assertEquals("gpt-6.3-astra · 最大", max.executionLabel(false))
        assertEquals("gpt-6.3-astra · Max", max.executionLabel(true))
        val stopped = device.copy(kind = "request", from_kind = "pai", to_kind = "device", status = "canceled",
            need_callback = true, outcome = null)
        assertEquals(true, stopped.isReference)
        assertEquals("→ Request to Mac", stopped.flow("Mac", true))
        val peer = device.copy(from_kind = "pai", title = "复核说明", receipt_source = "reply")
        val queued = peer.copy(kind = "request", status = "pending", outcome = null, description = "请核对 token=QA1063CANARY 完成情况。")
        assertEquals("→ 向 Ella 发起请求 · 复核说明", queued.flow("Ella", false))
        assertEquals("← 收到 Ella 的请求 · 复核说明", queued.flow("Ella", false, incoming = true))
        assertEquals("排队中 · 资料", markdownSummary("排队中 · [资料](file:///fixture)"))
        assertEquals(true, peer.isReference)
        assertEquals("← 收到 Ella 的回执 · 复核说明", peer.flow("Ella", false))
        assertEquals(false, device.copy(from_kind = "owner").isReference)
        val failed = device.copy(status = "failed", receipt_source = "reply", reason = "! 未能完成 · 检查执行工具状态和任务要求")
        assertEquals("← 收到 Mac 的回执", failed.flow("Mac", false))
        assertEquals("← Reply from Mac", failed.copy(outcome = "failed", phase = "succeeded").flow("Mac", true))
        assertEquals("← 收到调度反馈 · Mac", failed.copy(receipt_source = "dispatch").flow("Mac", false))
        assertEquals("← 收到反馈 · Mac", device.flow("Mac", false))
    }

    @Test fun cleansActivityTablesAndBareFileLinks() {
        val source = "### 交接\n- **检查** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\nfile:///fixture"
        assertEquals("交接 检查 文档 平台 状态 桌面 通过", markdownSummary(source))
    }

    @Test fun cleansCompactReceiptAndPreservesPlainPaths() {
        val receipt = """已在 `/tmp/workspace` 创建 [paico-mac-agy-check.md](file:///tmp/workspace/paico-mac-agy-check.md)。实际读回与校验结果如下： - **读回内容**： `PaiCo Mac 530\n` - **字节数**： 14 字节"""
        assertEquals("""已在 /tmp/workspace 创建 paico-mac-agy-check.md。实际读回与校验结果如下： 读回内容： PaiCo Mac 530\n 字节数： 14 字节""", markdownSummary(receipt))
        val plain = "my_var_name /tmp/paico-mac-agy-check.md 10 - 2"
        assertEquals(plain, markdownSummary(plain))
    }

    @Test fun flattensMarkdownBlocksAndKeepsLabelsAndLiteralCode() {
        val source = """
            # 结果
            > **粗体** __强调__ *斜体* _文本_ ~~旧版~~

            - [x] ![截图](https://example.test/s.png) ![](http://example.test/empty.png)
            * [文档](http://example.test/docs)
            + `my_var_name`
            1. 完成

            ```sh
            echo **literal**
            ```
        """.trimIndent()
        assertEquals("结果 粗体 强调 斜体 文本 旧版 截图 文档 my_var_name 完成 echo **literal**", markdownSummary(source))
        assertEquals("运行 echo **literal** 结束", markdownSummary("运行 ```sh echo **literal** ``` 结束"))
        assertEquals("flags - **literal**: x 10 - 2", markdownSummary("`flags - **literal**: x`  10 - 2"))
    }
}
