package com.paico.mobile

import org.junit.Assert.assertEquals
import org.junit.Test

class MarkdownSummaryTest {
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
