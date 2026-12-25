package com.paico.mobile

import androidx.compose.runtime.*
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import kotlinx.coroutines.*
import java.time.Instant

internal fun Conversation.hasTitleTarget(owner: String?) = !owner.isNullOrBlank() && (userId.isEmpty() || userId == owner) &&
    id.isNotBlank() && deletingAt.isBlank() && isMain != true && topicStatus != "archived" &&
    (topicStatus == "active" || lastMessageAt.isNotBlank() || preview.isNotBlank() || messages.any { it.role != "system" })

internal enum class TitleFailure(val zh: String, val en: String) {
    Empty("请输入标题", "Enter a title"),
    LongTitle("标题不能超过 60 个字符", "Use 60 characters or fewer"),
    Invalid("标题无效，请修改后重试。", "Enter a valid title and try again."),
    Denied("没有权限编辑此会话。", "You don’t have permission to edit this chat."),
    Context("对话内容还不够，可以先手动命名。", "Not enough conversation yet. Enter a title instead."),
    Offline("派派离线了，可以先手动命名。", "Your Pai is offline. Enter a title instead."),
    Unavailable("派派暂时无法生成标题，可以先手动命名。", "Your Pai can’t generate a title right now. Enter one instead."),
    Timeout("生成超时，请重试或手动输入。", "Generation timed out. Try again or enter a title."),
    Generate("暂时无法生成，稍后再试或手动输入。", "Couldn’t generate a title. Try again or type one."),
    Save("保存失败，标题未更改，请重试。", "Couldn’t save. Your title hasn’t changed. Try again."),
    Login("登录状态已失效，请重新登录。", "Your session expired. Sign in again."),
    Limit("暂时无法完成操作，请稍后再试。", "This action is temporarily unavailable. Try again later.");

    companion object {
        fun from(error: Exception, saving: Boolean): TitleFailure {
            val api = error as? ApiFailure
            return when (api?.body?.str("code")) {
                "INVALID_SESSION_TITLE" -> Invalid
                "SESSION_ACCESS_DENIED" -> Denied
                "INSUFFICIENT_CONTEXT" -> Context
                "PAI_HOST_OFFLINE" -> Offline
                "HOST_MODEL_UNAVAILABLE", "HOST_AGENT_UNAVAILABLE" -> Unavailable
                "HOST_TIMEOUT" -> Timeout
                "TITLE_GENERATION_FAILED" -> Generate
                else -> when (api?.status) {
                    401 -> Login
                    403 -> Denied
                    402, 429 -> Limit
                    else -> if (saving) Save else Generate
                }
            }
        }
    }
}

internal fun String.titleTrim() = trim { it.isWhitespace() || it == '\u0085' }
internal fun String.titleLength() = codePointCount(0, length)
private val lineBreaks = Regex("\\r\\n|[\\r\\n\\u0085\\u2028\\u2029]")

/** One editor owns its request. Selection and conversation drafts are never mutated here. */
internal class SessionTitleEditor(
    initial: Conversation,
    private val owner: String,
    private val repo: Repository,
    private val scope: CoroutineScope,
    val current: () -> Conversation?,
    private val commit: (Conversation) -> Unit
) {
    val original = initial.title
    var input by mutableStateOf(TextFieldValue(original, TextRange(0, original.length)))
        private set
    private var before by mutableStateOf<TextFieldValue?>(null)
    private var request by mutableStateOf<Job?>(null)
    var saving by mutableStateOf(false)
        private set
    var failure by mutableStateOf<TitleFailure?>(null)
        private set
    val generating get() = request != null && !saving
    val canUndo get() = before != null && request == null
    private val value get() = input.text.titleTrim()
    val count get() = value.titleLength()
    val validation get() = when {
        count == 0 -> TitleFailure.Empty
        count > 60 -> TitleFailure.LongTitle
        else -> null
    }
    val enabled get() = request == null && input.composition == null && failure != TitleFailure.Denied
    val canSave get() = enabled && validation == null && current()?.let { value != it.title.titleTrim() } == true

    fun edit(next: TextFieldValue) {
        if (saving) return
        if (next.text != input.text || next.composition != null) {
            cancel()
            if (failure != TitleFailure.Denied) failure = null
        }
        input = if (lineBreaks.containsMatchIn(next.text)) next.copy(text = next.text.replace(lineBreaks, " ")) else next
    }

    fun undo() {
        if (!canUndo) return
        edit(checkNotNull(before))
        before = null
    }

    fun close() {
        request?.cancel()
        request = null
    }

    fun cancel() {
        if (generating) close()
    }

    fun generate() {
        if (!enabled) return
        val session = current() ?: return
        runRequest(false) {
            val candidate = repo.generateChatSessionTitle(session.id).titleTrim()
            ensureActive()
            if (current() == null) return@runRequest
            require(candidate.titleLength() in 1..60 && !lineBreaks.containsMatchIn(candidate))
            before = input
            input = TextFieldValue(candidate, TextRange(candidate.length))
        }
    }

    fun save(expected: String) {
        if (!canSave) return
        val session = current()?.takeIf { it.title == expected } ?: return
        val submitted = value
        runRequest(true) {
            val result = repo.updateChatSession(session.id, submitted)
            ensureActive()
            val latest = current() ?: return@runRequest
            require(result.id == session.id && result.botId == session.botId && result.title == submitted &&
                (result.userId.isEmpty() || result.userId == owner))
            if (latest.title != submitted) {
                if (latest.title != expected) return@runRequest
                if (latest.updatedAt.isNotBlank() && result.updatedAt.isNotBlank()) {
                    check(!Instant.parse(latest.updatedAt).isAfter(Instant.parse(result.updatedAt)))
                }
            }
            commit(result)
        }
    }

    private fun runRequest(write: Boolean, action: suspend CoroutineScope.() -> Unit) {
        saving = write
        failure = null
        val job = scope.launch(start = CoroutineStart.LAZY) {
            try {
                action()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (isActive && current() != null) failure = TitleFailure.from(e, write)
            } finally {
                if (request === coroutineContext.job) {
                    request = null
                    saving = false
                }
            }
        }
        request = job
        job.start()
    }
}
