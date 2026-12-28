package com.paico.mobile

import androidx.compose.runtime.*
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit

internal data class TopicList(val ids: List<String>, val more: Boolean, val revision: Long)
internal data class TopicEditor(val bot: String, val split: TopicCard.Split? = null)

/** One instance per login. Only composed rows and the open Topics panel request pages. */
internal class TopicDirectory(private val model: AppModel) {
    private val permits = Semaphore(3)
    private val jobs = mutableMapOf<String, Job>()
    private val revisions = mutableStateMapOf<String, Long>()
    private var connection by mutableLongStateOf(0L)
    var selectedRevision by mutableLongStateOf(0L)
        private set
    val uncertain = mutableStateMapOf<String, Boolean>()
    private val sessions by derivedStateOf { model.book.sessions.associateBy { it.id } }
    private val pages = mutableStateMapOf<String, TopicList>()
    val failures = mutableStateMapOf<String, Boolean>()
    val pending = mutableStateMapOf<String, Boolean>()
    val edits = mutableStateMapOf<String, String>()
    var editor by mutableStateOf<TopicEditor?>(null)
    var navigation = 0L

    private fun current(repo: Repository, owner: Account, bot: String) =
        model.topics === this && model.activeRepository === repo &&
            model.workspaceAccount?.let { it.user_id == owner.user_id && it.subject == owner.subject } == true &&
            model.workspaceBots.any { it.id == bot && it.deletingAt.isBlank() }

    private val tabs = mutableStateMapOf<String, TopicTabs>()

    fun session(id: String) = sessions[id]

    fun visit(target: Selection) {
        val bot = target.bot
        if (bot.isBlank()) return
        val id = target.conversation.takeIf { it.isNotBlank() && sessions[it]?.isMain != true }
        tabs[bot] = (tabs[bot] ?: TopicTabs()).visit(id, rows(bot).map { it.id }.takeIf { list(bot) != null })
    }

    fun visible(target: Selection): SessionTabs {
        val bot = target.bot
        val rows = tabs[bot]?.open.orEmpty().mapNotNull { id ->
            sessions[id]?.takeIf { (it.topicStatus != "archived" || id == target.conversation) && it.botId == bot && it.isMain != true && it.deletingAt.isEmpty() &&
                (it.userId.isEmpty() || it.userId == model.workspaceAccount?.user_id) }
        }
        return (listOfNotNull(main(bot)) + rows).asTabs(target)
    }

    fun close(target: Selection) {
        val bot = target.bot
        val state = tabs[bot] ?: return
        if (target.conversation !in state.open) return
        val remaining = state.close(target.conversation)
        tabs[bot] = remaining
        if (model.selection == target) {
            val next = remaining.history.lastOrNull()?.takeIf { id -> id in remaining.open && sessions[id]?.botId == bot }
            model.selectSession(bot, next.orEmpty())
        }
    }

    fun reconcile(removedBots: Set<String>) {
        for (bot in removedBots) {
            tabs.remove(bot)
            for (archived in listOf(false, true)) {
                val key = key(bot, archived)
                jobs[key]?.cancel()
                pages.remove(key)
                failures.remove(key)
            }
        }
        tabs.toMap().forEach { (bot, state) ->
            val ids = state.open.filterTo(mutableSetOf()) { id ->
                sessions[id]?.let { it.botId == bot && it.deletingAt.isEmpty() && it.isMain != true &&
                    (it.topicStatus != "archived" || model.selection.conversation == id) } == true
            }
            if (ids.size < state.open.size) tabs[bot] = state.retain(ids)
        }
    }

    fun invalidate(bot: String) { revisions[bot] = (revisions[bot] ?: 0L) + 1 }
    fun revision(bot: String) = connection + (revisions[bot] ?: 0L)
    fun receive(event: WorkspaceEvent?) {
        if (event == null) { connection++; selectedRevision++; return }
        if (event.systemMessage) return
        val id = when (event.type) {
            "session.updated" -> event.resourceId
            "message.created" -> event.payload.str("session_id")
            else -> return
        }
        val bot = event.payload.str("bot_id").ifBlank { model.book.sessions.find { it.id == id }?.botId.orEmpty() }
        if (bot.isNotBlank()) invalidate(bot)
        if (event.type == "session.updated" && id == model.selection.conversation) selectedRevision++
        if (event.type == "message.created" && event.payload.str("operation") == "update") {
            val row = model.book.sessions.find { it.id == id && it.isMain == true } ?: return
            val proposal = event.resourceId
            if (row.messages.none { it.id == proposal && (it.topicCard as? TopicCard.Split)?.status == "pending" }) return
            action("read:$proposal", bot) { repo, _, _ -> model.readProposal(repo, row, proposal) }
        }
    }

    fun main(bot: String) = model.book.sessions.singleOrNull {
        it.botId == bot && it.isMain == true && it.deletingAt.isEmpty() && it.connectorKind.isEmpty() && it.externalChatId.isEmpty() &&
            (it.userId.isEmpty() || it.userId == model.workspaceAccount?.user_id)
    }
    fun key(bot: String, archived: Boolean) = if (archived) "archived:$bot" else "active:$bot"
    fun list(bot: String, archived: Boolean = false) = pages[key(bot, archived)]
    fun rows(bot: String, archived: Boolean = false, limit: Int = Int.MAX_VALUE): List<Conversation> {
        val ids = list(bot, archived)?.ids?.take(limit) ?: return emptyList()
        return ids.mapNotNull { sessions[it]?.takeIf { row ->
            row.botId == bot && row.isMain == false && row.deletingAt.isEmpty() &&
                row.topicStatus == (if (archived) "archived" else "active")
        } }
    }

    fun load(bot: String, archived: Boolean = false, next: Boolean = false) {
        val repo = model.activeRepository ?: return
        val owner = model.workspaceAccount ?: return
        val key = key(bot, archived)
        val old = pages[key]
        val stamp = revision(bot)
        if (next && old?.more != true || !next && old?.revision == stamp) return
        if (jobs[key]?.isActive == true) return
        val offset = if (next && old?.revision == stamp) old.ids.size else 0
        val status = if (archived) "archived" else "active"
        val limit = if (next || archived) 30 else (old?.ids?.size ?: 4).coerceIn(4, 100)
        failures.remove(key)
        pending[key] = true
        jobs[key] = model.viewModelScope.launch(start = CoroutineStart.LAZY) {
            try {
                delay(80)
                val page = recoverMobileRead {
                    permits.withPermit {
                        if (!current(repo, owner, bot) || stamp != revision(bot) || !model.foreground) throw CancellationException()
                        repo.topicPage(owner.user_id, bot, status, limit, offset)
                    }
                }
                if (!current(repo, owner, bot) || stamp != revision(bot)) return@launch
                val previous = if (offset == 0) emptyList() else old!!.ids
                val ids = (previous + page.items.map { it.id }).distinct()
                require(!page.hasMore || ids.size > previous.size)
                model.mergeTopics(page.items + page.main)
                pages[key] = TopicList(ids, page.hasMore, stamp)
                if (!archived) tabs[bot]?.let { tabs[bot] = it.seed(ids) }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { if (current(repo, owner, bot)) failures[key] = true }
            finally {
                pending.remove(key)
                jobs.remove(key)
                if (current(repo, owner, bot) && stamp != revision(bot)) load(bot, archived)
            }
        }.also { it.start() }
    }

    private fun action(key: String, bot: String, block: suspend (Repository, String, () -> Boolean) -> Unit) {
        val repo = model.activeRepository ?: return
        val account = model.workspaceAccount ?: return
        if (key in pending || !current(repo, account, bot)) return
        val route = navigation
        fun samePage() = current(repo, account, bot) && navigation == route && model.page == Page.Bots &&
            model.selection.bot == bot && !model.globalSearchOpen && model.taskDetail == null
        pending[key] = true
        failures.remove(key)
        model.viewModelScope.launch {
            try { block(repo, account.user_id, ::samePage) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (current(repo, account, bot)) {
                    failures[key] = true
                    invalidate(bot)
                }
            } finally { pending.remove(key) }
        }
    }

    fun create(edit: TopicEditor, title: String) = action("create", edit.bot) { repo, owner, samePage ->
        val row = repo.createTopic(owner, edit.bot, title)
        if (!samePage() || editor !== edit) return@action
        editor = null
        invalidate(edit.bot)
        openCreated(row)
    }

    private fun openCreated(row: Conversation) {
        val target = row.creationTarget(sessions[row.id]) ?: return
        model.mergeTopics(listOf(target), mutation = true)
        model.openChat(target.botId, target.id)
    }

    fun archive(row: Conversation) = action(row.id, row.botId) { repo, owner, _ ->
        val status = if (row.topicStatus == "active") "archived" else "active"
        val changed = repo.changeTopic(owner, row, status)
        if (model.topics !== this || model.activeRepository !== repo || model.workspaceAccount?.user_id != owner) return@action
        model.mergeTopics(listOf(changed), mutation = true)
        invalidate(row.botId)
    }

    fun checkDecision(main: Conversation, id: String) = action(id, main.botId) { repo, _, _ ->
        model.readProposal(repo, main, id)
        if (uncertain[id] == true) throw ApiFailure(409)
        uncertain.remove(id)
    }

    fun decide(main: Conversation, split: TopicCard.Split, accept: Boolean) {
        if (main.isMain != true || model.viewedConversation != main.id || split.status != "pending" ||
            model.book.sessions.singleOrNull { it.id == main.id }?.messages?.none { it.topicCard == split } != false) return
        val id = split.proposal
        if (id in uncertain) return
        val title = if (accept) edits[id] ?: split.title else null
        action(id, main.botId) { repo, owner, samePage ->
            val (result, created) = try {
                repo.decideTopic(owner, main, id, title)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (model.topics === this && model.activeRepository === repo &&
                    (e !is ApiFailure || e.status == 409 || e.status >= 500)) {
                    val resolved = e is ApiFailure && e.body.str("code") == "TOPIC_SPLIT_RESOLVED"
                    uncertain[id] = resolved
                    model.readProposal(repo, main, id)
                    if (!resolved) uncertain.remove(id)
                }
                throw e
            }
            if (model.topics !== this || model.activeRepository !== repo || model.workspaceAccount?.user_id != owner) return@action
            if (!model.settleProposal(main, result)) return@action
            edits.remove(id)
            invalidate(main.botId)
            if (created != null && samePage() && model.viewedConversation == main.id &&
                model.selection == Selection(main.botId, main.id)) {
                openCreated(created)
            }
        }
    }

    private suspend fun find(repo: Repository, owner: String, bot: String, id: String,
                             statuses: List<String>, current: () -> Boolean): Conversation? {
        for (status in statuses) {
            var offset = 0
            do {
                if (!current()) return null
                val page = permits.withPermit { repo.topicPage(owner, bot, status, 100, offset) }
                if (!current()) return null
                page.items.find { it.id == id }?.let { return it }
                offset += page.items.size
            } while (page.hasMore)
        }
        return null
    }

    // For an older open topic, check its opposite list only when that specific
    // session changes. Never infer an archive decision from the execution state.
    suspend fun checkSelected(row: Conversation) {
        val repo = model.activeRepository ?: return
        val account = model.workspaceAccount ?: return
        val stamp = revision(row.botId)
        fun confirmed() = list(row.botId, row.topicStatus == "archived")?.let {
            it.revision == stamp && row.id in it.ids
        } == true
        if (confirmed()) return
        delay(160)
        if (confirmed()) return
        val statuses = when (row.topicStatus) {
            "archived" -> listOf("active")
            "active" -> listOf("archived")
            else -> listOf("active", "archived")
        }
        try {
            val target = find(repo, account.user_id, row.botId, row.id, statuses) {
                stamp == revision(row.botId) && current(repo, account, row.botId) && model.selection.conversation == row.id &&
                    sessions[row.id]?.topicStatus == row.topicStatus
            }
            if (target != null) model.mergeTopics(listOf(target))
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { /* Revalidate on the next ready or session invalidation. */ }
    }

    /** A link may point outside both loaded pages. Resolve by ID, never by title or rank. */
    fun openTopic(bot: String, id: String) = action("link:$id", bot) { repo, owner, samePage ->
        val target = find(repo, owner, bot, id, listOf("active", "archived"), samePage) ?: throw ApiFailure(404)
        model.mergeTopics(listOf(target))
        model.openChat(bot, id)
    }
}
