package com.paico.mobile

import android.content.Context
import com.paico.networkbase.push.*
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test
import java.util.concurrent.CopyOnWriteArrayList

class PushIntegrationTest {
    @Test fun linksValidateExactly() {
        assertEquals(SkiffPushLink.Conversation("bot", "session"), SkiffPushLink.parse("skiff://bot/bot/session/session"))
        for (url in listOf("skiff://home", "https://bot/bot/session/session", "skiff://bot/b/session/s?x=1", "skiff://bot/b/session/a%2Fb"))
            assertEquals(SkiffPushLink.Home, SkiffPushLink.parse(url))
    }

    @Test fun clickReopensOriginalSessionInsteadOfDraftOrOtherPai() {
        val original = Conversation("original", "pai", messages = listOf(Message("assistant", "Latest reply")))
        val other = Conversation("other", "ella")
        val workspace = Workspace(bots = listOf(Bot("ella", "Ella"), Bot("pai", "Pai")), sessions = listOf(other, original))
        val payload = NotificationHelper.parseExtras(mapOf("deep_link" to "skiff://bot/pai/session/original"))
        val queue = PushLinkQueue()
        queue.submit(requireNotNull(payload.deepLink))
        val target = queue.take(true, false) as SkiffPushLink.Conversation
        assertEquals(PushFailureAction.Retry, pushFailureAction(ApiFailure(503), verifiedTarget = false))
        val shelf = SessionShelf().hide(original).reopen(original)
        val selection = Selection(target.bot, target.session).reconcile(workspace, SessionBook(shelf.listCandidates(workspace.sessions)))
        val draft = NewSessionDraft(SessionDraftKey("account", "pai"))
        val panel = activityRows(target.bot, null, null, shelf.visible(workspace.sessions, target.bot, current = selection), original, draft.render())
        assertEquals(Selection("pai", "original"), selection)
        assertEquals(listOf("original", draft.draftSessionId), panel.map { it.id })
        assertEquals("Latest reply", panel.single { it.id == selection.conversation }.messages.last().text)
    }

    @Test fun busyAndReconnectKeepLatestExactTargetWithoutRedirectingHome() {
        val queue = PushLinkQueue()
        queue.submit("skiff://bot/a/session/first")
        assertNull(queue.take(signedIn = false, preview = false, ready = false))
        assertNull(queue.take(signedIn = true, preview = false, ready = false))
        assertEquals(SkiffPushLink.Conversation("a", "first"), queue.take(true, false, ready = true))
        queue.submit("skiff://bot/a/session/second")
        assertEquals(SkiffPushLink.Conversation("a", "second"), queue.take(true, false))
        queue.submit("skiff://bot/b/session/third")
        queue.restoreIfEmpty(SkiffPushLink.Conversation("a", "second"))
        assertEquals(SkiffPushLink.Conversation("b", "third"), queue.take(true, false))
        val reset = java.net.SocketException("Connection reset")
        assertEquals(PushFailureAction.OpenCached, pushFailureAction(reset, verifiedTarget = true))
        assertEquals(PushFailureAction.Retry, pushFailureAction(reset, verifiedTarget = false))
        assertEquals(PushFailureAction.KeepCurrent, pushFailureAction(ApiFailure(500), verifiedTarget = true))
        assertEquals(PushFailureAction.Home, pushFailureAction(ApiFailure(404), verifiedTarget = true))
        assertEquals(PushFailureAction.Home, pushFailureAction(ApiFailure(403), verifiedTarget = false))
    }

    @Test fun coldAndWarmClicksWaitForRealAccountAndAreConsumedOnce() {
        val queue = PushLinkQueue()
        queue.submit("skiff://bot/bot/session/old")
        assertNull(queue.take(false, false))
        assertEquals(SkiffPushLink.Conversation("bot", "old"), queue.take(true, false))
        assertNull(queue.take(true, false))
        queue.submit("skiff://bot/bot/session/new")
        assertEquals(SkiffPushLink.Conversation("bot", "new"), queue.take(true, false))
        queue.submit("skiff://bot/bot/session/ignored")
        assertNull(queue.take(true, true))
        assertNull(queue.take(true, false))
    }

    @Test fun previewDoesNotRegisterAndLogoutRejectsLateToken() = runBlocking {
        var tokenCallback: ((String) -> Unit)? = null
        val adapter = object : PushChannelAdapter {
            override val channel = PushChannel.XIAOMI
            override val vendor = PushVendor.XIAOMI
            override fun isAvailable(context: Context?) = true
            override fun register(context: Context?, onToken: (String) -> Unit, onError: (Throwable) -> Unit) {
                tokenCallback = onToken
            }
            override fun unregister(context: Context?) {}
        }
        val requests = CopyOnWriteArrayList<Triple<String,String,String?>>()
        val transport = object : PushHttpTransport {
            override fun request(method: String, url: String, headers: Map<String,String>, jsonBody: String?): PushHttpResponse {
                assertEquals("Bearer access", headers["Authorization"])
                requests.add(Triple(method,url,jsonBody))
                return PushHttpResponse(204,"")
            }
        }
        val client = SkiffPushSession(null,this,"device",Gateway("https://example.test"),{"access"},
            {listOf(adapter)},{"Xiaomi"},{"Xiaomi"},transport)
        client.login("scope",true); assertNull(tokenCallback)
        client.login("scope",false); assertNotNull(tokenCallback)
        tokenCallback!!("real-token")
        withTimeout(3000) { while (requests.isEmpty()) delay(10) }
        client.logout()
        tokenCallback!!("late-token")
        delay(50)
        assertEquals(listOf("POST","DELETE"), requests.map { it.first })
        assertTrue(requests[0].third!!.contains("\"channel\":\"xiaomi\""))
        assertFalse(requests[0].third!!.contains("user_id"))
        assertEquals("https://example.test/push/v1/devices/device?app_id=skiff",requests[1].second)
    }
}
