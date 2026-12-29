package com.paico.mobile

import com.google.gson.JsonObject

internal fun String.validTopicTitle() = titleTrim().titleLength() in 1..60

private fun JsonObject.nonEmpty(key: String) = getAsJsonPrimitive(key)
    .also { require(it.isString && it.asString.isNotBlank()) }.asString

/** Optional cards are inert when malformed. Never interpret compatibility text as a decision. */
sealed interface TopicCard {
    data class Split(val proposal: String, val status: String, val title: String, val summary: String,
                     val sessionId: String?) : TopicCard
    data class Context(val source: String, val proposal: String, val summary: String) : TopicCard
    data class Directed(val source: String, val bot: String, val ask: Boolean, val conclusion: String?) : TopicCard

    companion object {
        internal fun split(data: JsonObject, proposal: String): Split {
            require(data.nonEmpty("proposal_id") == proposal)
            val status = data.nonEmpty("status")
            val target = if (status == "accepted") data.nonEmpty("session_id") else {
                require(status in setOf("pending", "declined", "expired") && data["session_id"]?.isJsonNull != false)
                null
            }
            return Split(proposal, status, data.nonEmpty("title").also { require(it.validTopicTitle()) },
                data.nonEmpty("context_summary"), target)
        }

        internal fun from(row: JsonObject): TopicCard? {
            if (row.str("role") != "assistant" || row.str("status", "sent") != "sent" ||
                row.obj("question_card") != null || row.obj("execution_route") != null ||
                row.obj("task_card") != null || row.obj("resource_card") != null) return null
            val kind = listOf("topic_split", "topic_context", "topic_message")
                .singleOrNull { row[it]?.isJsonNull == false } ?: return null
            val data = row.obj(kind) ?: return null
            return runCatching {
                val id = row.nonEmpty("id")
                when (kind) {
                    "topic_split" -> split(data, id)
                    "topic_context" -> Context(data.nonEmpty("source_session_id"), data.nonEmpty("proposal_id"), data.nonEmpty("context_summary"))
                    else -> Directed(data.nonEmpty("source_session_id"), data.nonEmpty("source_bot_id"),
                        data.getAsJsonPrimitive("ask").also { require(it.isBoolean) }.asBoolean,
                        data["conclusion"]?.takeUnless { it.isJsonNull }?.let { data.nonEmpty("conclusion") })
                }
            }.getOrNull()
        }
    }
}

private fun JsonObject.topicRow(owner: String, bot: String, status: String?): Conversation {
    require(nonEmpty("user_id") == owner && nonEmpty("bot_id") == bot)
    nonEmpty("id")
    return Conversation.from(this).also {
        require(it.isMain == (status == null) && it.topicStatus == status && it.deletingAt.isEmpty())
        require(it.connectorKind.isBlank() && it.externalChatId.isBlank())
        if (status != null && it.collaborationId == null) nonEmpty("title")
    }
}

internal data class TopicPage(val main: Conversation, val items: List<Conversation>, val hasMore: Boolean) {
    companion object {
        fun from(data: JsonObject, owner: String, bot: String, status: String): TopicPage {
            val main = data.getAsJsonObject("main_session").topicRow(owner, bot, null)
            require(data.has("items") && (data["items"].isJsonArray || data["items"].isJsonNull))
            val items = data.rows("items").map { it.topicRow(owner, bot, status) }
            val more = data.getAsJsonPrimitive("has_more").also { require(it.isBoolean) }.asBoolean
            require((items.isNotEmpty() || !more) && items.none { it.id == main.id } && items.distinctBy { it.id }.size == items.size)
            return TopicPage(main, items, more)
        }
    }
}

internal suspend fun Repository.topicPage(owner: String, bot: String, status: String, limit: Int, offset: Int) =
    TopicPage.from(topicBots.request("/api/v1/bots/${enc(bot)}/topics?status=$status&limit=$limit&offset=$offset").asJsonObject,
        owner, bot, status)

internal suspend fun Repository.createTopic(owner: String, bot: String, title: String): Conversation {
    require(title.validTopicTitle())
    return topicBots.request("/api/v1/bots/${enc(bot)}/topics", "POST", json("title" to title.titleTrim())).asJsonObject
        .topicRow(owner, bot, "active")
}

internal suspend fun Repository.changeTopic(owner: String, row: Conversation, status: String): Conversation {
    require(row.isMain == false && status in setOf("active", "archived"))
    return sessionEndpoint.request("/api/v1/sessions/${enc(row.id)}/topic", "PATCH", json("status" to status))
        .asJsonObject.topicRow(owner, row.botId, status).also { require(it.id == row.id) }
}

internal suspend fun Repository.decideTopic(owner: String, main: Conversation, proposal: String,
                                            title: String?): Pair<TopicCard.Split, Conversation?> {
    require(main.isMain == true && (main.userId.isEmpty() || main.userId == owner) && proposal.isNotBlank())
    val body = json("proposal_id" to proposal, "decision" to if (title != null) "accept" else "decline")
    if (title != null) {
        require(title.validTopicTitle())
        body.addProperty("title", title.titleTrim())
    }
    val data = sessionEndpoint.request("/api/v1/sessions/${enc(main.id)}/topic-split", "POST", body).asJsonObject
    val split = TopicCard.split(data.getAsJsonObject("topic_split"), proposal)
    if (title == null) {
        require(split.status == "declined")
        return split to null
    }
    val created = data.getAsJsonObject("session").topicRow(owner, main.botId, "active")
    require(split.status == "accepted" && created.id != main.id && created.id == split.sessionId &&
        created.id == data.nonEmpty("session_id"))
    return split to created
}

// An SSE-triggered read may already know a newer title or an archive decision.
internal fun Conversation.creationTarget(known: Conversation?): Conversation? {
    if (known == null) return this
    if (known.id != id || known.botId != botId || known.userId.isNotEmpty() && known.userId != userId ||
        known.isMain == true || known.deletingAt.isNotEmpty() || known.connectorKind.isNotEmpty() ||
        known.externalChatId.isNotEmpty()) return null
    return when (known.topicStatus) {
        null -> this
        "active" -> if (known.messages.isEmpty() && known.beforeCursor == null && messages.isNotEmpty() && !olderThan(known))
            known.copy(messages = messages, beforeCursor = beforeCursor, runtimeActivity = runtimeActivity ?: known.runtimeActivity)
        else known
        else -> null
    }
}

internal fun Conversation.archivedSince(previous: Conversation?) =
    previous?.id == id && previous.botId == botId && previous.topicStatus == "active" && topicStatus == "archived"

// Workspace summaries can omit topic_status. A stale timeline must not restore a resolved action.
internal fun Conversation.mergeTopicState(previous: Conversation?): Conversation {
    if (previous == null || previous.id != id || previous.botId != botId || this === previous ||
        (userId.isNotEmpty() && previous.userId.isNotEmpty() && userId != previous.userId)) return this
    val status = topicStatus ?: previous.topicStatus?.takeIf { isMain == false }?.let {
        if (closedAt.isNotEmpty()) "archived" else it
    }
    if (isMain != true) return if (status == topicStatus) this else copy(topicStatus = status)
    if (messages === previous.messages && window === previous.window) return this
    val resolved = sequenceOf(previous.messages, previous.window?.messages.orEmpty(), messages, window?.messages.orEmpty())
        .flatten().mapNotNull { it.topicCard as? TopicCard.Split }
        .filter { it.status != "pending" }.associateBy { it.proposal }
    if (resolved.isEmpty()) return this
    return updateCards { message ->
        val card = resolved[message.id]
        if (card != null && (message.topicCard as? TopicCard.Split)?.status == "pending") message.copy(topicCard = card) else message
    }
}
