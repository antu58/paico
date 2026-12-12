package com.skiff.mobile

internal class EllaUnavailable : Exception()

internal object NewPaiDelegation {
    private const val zh = "请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\n"
    private const val en = "Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\n"

    fun message(description: String, english: Boolean) = (if (english) en else zh) + description.trim()

    fun description(message: String): String? =
        listOf(zh, en).firstOrNull { message.startsWith(it) }
            ?.let { message.removePrefix(it).trim().takeIf(String::isNotBlank) }
}
