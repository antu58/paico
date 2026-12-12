package com.skiff.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class NewPaiDelegationTest {
    @Test fun localizedMessagePreservesDescriptionAndSecretaryRecognition() {
        val description = "  Design assistant\nFocus on accessibility  "
        assertEquals("请帮我新建一位派派，根据以下说明为 TA 建立清晰的自我认知和自我介绍：\n\nDesign assistant\nFocus on accessibility", NewPaiDelegation.message(description, false))
        assertEquals("Please create a new Pai for me and write a clear self-identity and introduction based on this description:\n\nDesign assistant\nFocus on accessibility", NewPaiDelegation.message(description, true))
        assertEquals(description.trim(), NewPaiDelegation.description(NewPaiDelegation.message(description, true)))
        assertNull(NewPaiDelegation.description("ordinary message"))
        val protected = Bot("ella", "Ella", is_protected = true)
        assertEquals(protected, Workspace(bots = listOf(Bot("other", "Other"), protected)).secretary)
        assertEquals("secretary", Workspace(bots = listOf(Bot("secretary", "Ella", kind = "secretary"))).secretary?.id)
        assertNull(Workspace().secretary)
    }

    @Test fun previewDelegationCreatesPaiOnceInNewEllaConversation() = runBlocking {
        val endpoint = PreviewEndpoint(true)
        val repo = Repository(endpoint, "preview")
        val initial = repo.load()
        val ella = requireNotNull(initial.secretary)
        val message = NewPaiDelegation.message("Design assistant", true)
        val id = newDraftSessionId()
        val key = newDraftSessionId()
        repo.chatDelivery(ella.id, message, "", newSessionId = id, clientMessageId = key)
        repo.chatDelivery(ella.id, message, "", newSessionId = id, clientMessageId = key)
        val updated = repo.load()
        val created = updated.bots.single { it.id !in initial.bots.map(Bot::id) }
        assertEquals("Design assistant", created.name)
        assertEquals("Design assistant", created.persona)
        val chat = updated.sessions.single { it.id == id }
        assertEquals(ella.id, chat.botId)
        assertEquals(message, chat.messages.first().text)
        assertTrue(chat.messages.last().text.contains("I've created the Pai"))
        assertTrue(WorkspaceEvent("1", "bot.updated", created.id, json(), "bot").invalidatesWorkspace())
        val delta = mergeWorkspace(initial, json("cursor" to "next", "bots" to updated.bots))
        assertEquals(updated.bots.map(Bot::id), delta.bots.map(Bot::id))
    }
}
