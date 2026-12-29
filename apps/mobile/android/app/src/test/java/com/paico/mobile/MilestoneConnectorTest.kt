package com.paico.mobile

import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.withContext
import kotlinx.coroutines.Dispatchers
import com.sun.net.httpserver.HttpServer
import java.net.InetSocketAddress
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.Executors
import org.junit.Assert.*
import org.junit.Test

class MilestoneConnectorTest {
    @Test fun reopenConnectorKeepsSeededTopic() = runBlocking {
        val repo = Repository(PreviewEndpoint(false), "preview")
        val topic = repo.topicPage("preview", "bot-1", "active", 100, 0).items.single { it.title == "需求确认" }
        val id = repo.saveConnector(topic.botId, "", json("name" to "收件", "kind" to "feishu",
            "default_topic_id" to topic.id, "config" to json("app_id" to "demo", "app_secret" to "fixture"))).str("id")
        val workspace = repo.load()
        val target = workspace.bots.single { it.id == topic.botId }.connectors.single { it.id == id }.default_topic_id
        val row = workspace.sessions.single { it.id == target }
        assertEquals(topic.title, row.title)
        assertEquals(false, row.isMain)
        assertEquals("active", row.topicStatus)
        assertEquals(topic.userId, row.userId)
    }

    @Test fun defaultDestinationFollowsOnlyAnActiveTopicOfThisPai() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "preview")
        val bot = "bot-2"
        val page = repo.topicPage("preview", bot, "active", 100, 0)
        val topic = page.items.first()
        val create = repo.saveConnector(bot, "", json("name" to "Inbox", "kind" to "feishu", "enabled" to true,
            "default_topic_id" to topic.id, "config" to json("app_id" to "demo", "app_secret" to "fixture")))
        val key = create.str("id")
        fun receive() = preview.receivePreviewIM(key, "room", "Review")
        suspend fun set(id: String) = repo.saveConnector(bot, key, json("default_topic_id" to id))
        assertEquals(topic.id, receive())
        assertEquals(topic.id, repo.connectors(bot).single().default_topic_id)
        assertTrue(runCatching { set("s-1") }.isFailure)
        set("")
        assertEquals(page.main.id, receive())
        set(topic.id)
        val archived = repo.changeTopic("preview", topic, "archived")
        assertTrue(runCatching { set(topic.id) }.isFailure)
        repo.changeTopic("preview", archived, "active")
        assertEquals(page.main.id, receive())
        assertTrue(repo.connectors(bot).single().topic_unavailable)
        set(topic.id)
        repo.deleteConversation(topic.id)
        assertEquals(page.main.id, receive())
        assertTrue(repo.connectors(bot).single().topic_unavailable)
    }

    @Test fun imAccountsBelongToMembersAndPreserveStoredSecrets() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        for ((kind, accountKey, secretKey) in listOf(Triple("feishu", "app_id", "app_secret"), Triple("wechat", "bot_id", "secret"))) {
            val config = json(accountKey to "platform_account", secretKey to "fixture-secret", "allowed_senders" to listOf("sender"))
            val row = repo.saveConnector("bot-2", "", json("name" to kind, "kind" to kind, "enabled" to true, "config" to config))
            val id = row.str("id")
            assertEquals("bot-2", row.str("bot_id"))
            assertFalse(row.toString().contains("fixture-secret"))
            val edited = repo.saveConnector("bot-2", id, json("config" to json("allowed_senders" to emptyList<String>())))
            assertEquals("platform_account", edited.obj("config")!!.str(accountKey))
            assertTrue(edited.obj("config")!!.str("has_"+secretKey).toBoolean())
            assertTrue(repo.testConnector("bot-2", id).str("ok").toBoolean())
            assertTrue(repo.connectorStatus("bot-2", id).str("last_tested_at").isNotBlank())
            assertEquals(id, repo.load().bots.single { it.id == "bot-2" }.connectors.single().id)
            repo.deleteConnector("bot-2", id)
            assertTrue(repo.connectors("bot-2").isEmpty())
        }
    }

    @Test fun cancelledSnapshotReleasesImmediatelyAndNextRequestCanFinish() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val started = CountDownLatch(1)
        val release = CountDownLatch(1)
        val workers = Executors.newCachedThreadPool()
        server.executor = workers
        server.createContext(fixtureWorkspace) { exchange ->
            exchange.use {
                started.countDown()
                release.await(10, TimeUnit.SECONDS)
                runCatching { exchange.sendResponseHeaders(200, -1) }
            }
        }
        server.createContext("/api/me") { exchange ->
            exchange.use {
                val body = "{\"user_id\":\"fresh\"}".toByteArray()
                exchange.sendResponseHeaders(200, body.size.toLong())
                exchange.responseBody.write(body)
            }
        }
        server.start()
        try {
            val transport = HttpTransport(Gateway("http://127.0.0.1:${server.address.port}"))
            val stale = launch { transport.send("/api/v1/workspace", "GET", null, emptyMap()) }
            assertTrue(withContext(Dispatchers.IO) { started.await(2, TimeUnit.SECONDS) })
            withTimeout(1000) { stale.cancelAndJoin() }
            assertEquals("fresh", withTimeout(1000) {
                transport.send("/api/me", "GET", null, emptyMap()).value.asJsonObject.str("user_id")
            })
        } finally {
            release.countDown()
            server.stop(0)
            workers.shutdownNow()
        }
    }

    @Test fun onlyDefaultProtectedMemberNamesAreLocalizedAndAvatarIsPreserved() {
        for (name in listOf("艾拉", "小秘书")) {
            val bot = Bot("secretary", name, kind = "secretary", avatar = "mascot:cloudlet", avatar_file_id = "avatar-id")
            assertEquals("Ella", bot.displayName(true))
            assertEquals("艾拉", bot.displayName(false))
            assertEquals("avatar-id", bot.avatar_file_id)
            assertEquals("mascot:cloudlet", bot.avatarId)
        }
        for (name in listOf("我的助手", "Secretary", "Ella")) {
            val custom = Bot("secretary", name, kind = "secretary")
            assertEquals(name, custom.displayName(false))
            assertEquals(name, custom.displayName(true))
        }
        assertEquals("艾拉", Bot("regular", "艾拉").displayName(true))
    }

    @Test fun previewOffersAllRealAvatarIdsAndPersistsSelection() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val choices = repo.avatars()
        assertEquals(SoftAvatarCatalog.preview().assets().map { it.id }, choices.map { it.id })
        val bot = repo.load().bots.single { it.id == "bot-1" }
        assertEquals("mascot:lion", bot.avatarId)
        for (avatar in listOf("mascot:scallop", "mascot:D1", "mascot:ella")) {
            assertTrue(runCatching { repo.saveBot(bot.copy(avatar = avatar), bot) }.exceptionOrNull() is ApiFailure)
        }
        repo.saveBot(bot.copy(avatar = "mascot:design"), bot)
        val changed = repo.load().bots.single { it.id == bot.id }
        assertEquals("mascot:design", changed.avatarId)
        repo.saveBot(changed.copy(avatar = "mascot:H1"), changed)
        assertEquals("mascot:cat", repo.load().bots.single { it.id == bot.id }.avatarId)
    }
}
