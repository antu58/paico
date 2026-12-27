package com.paico.mobile

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import java.net.SocketTimeoutException
import java.time.Instant
import java.time.OffsetDateTime
import java.util.UUID
import kotlin.coroutines.coroutineContext

internal const val githubAuthorizationPage = "https://github.com/login/device"
private val sessionPattern = Regex("[a-f0-9]{32}")
private val codePattern = Regex("[A-Z0-9]{4}-[A-Z0-9]{4}")
private val expiryPattern = Regex("""[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|[+-][0-9]{2}:[0-9]{2})""")

// This public projection deliberately has no session or challenge fields.
data class DeviceTool(val id: String, val name: String, val installed: Boolean?, val logged_in: Boolean?,
                      val status: String, val account_label: String, val supports_remote_login: Boolean?, val login_flow: String, val manageable: Boolean = false) {
    val added get() = installed == true || status == "installing" || status == "install_failed"
    enum class State { LoggedIn, LoggedOut, NotInstalled, Unknown }
    val state get() = when {
        status == "logged_in" && installed == true && logged_in == true -> State.LoggedIn
        status == "logged_out" && installed == true && logged_in == false -> State.LoggedOut
        status == "not_installed" && installed == false && logged_in == false -> State.NotInstalled
        else -> State.Unknown
    }
    val canDisconnect get() = id == "github" && state == State.LoggedIn
    val canSignIn get() = id == "github" && state == State.LoggedOut && supports_remote_login == true && login_flow == "device_code"

    companion object {
        internal fun from(row: JsonObject) = DeviceTool(row.toolString("id").orEmpty(), row.toolString("name").orEmpty(),
            row.toolBool("installed"), row.toolBool("logged_in"), row.toolString("status").orEmpty(),
            row.toolString("account_label").orEmpty(), row.toolBool("supports_remote_login"), row.toolString("login_flow").orEmpty(), row.toolBool("manageable") == true)
        internal fun preview(state: State) = DeviceTool("github", "GitHub", state != State.NotInstalled, state == State.LoggedIn,
            when (state) {
                State.LoggedIn -> "logged_in"
                State.LoggedOut -> "logged_out"
                State.NotInstalled -> "not_installed"
                State.Unknown -> "unknown"
            }, if (state == State.LoggedIn) "octo-preview" else "", state != State.NotInstalled, "device_code", true)
    }
}

private fun JsonObject.toolString(key: String) = get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }?.asString
private fun JsonObject.toolBool(key: String) = get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }?.asBoolean
internal fun JsonObject.deviceTools() = get("tools")?.takeIf { it.isJsonArray }?.asJsonArray?.mapNotNull {
    it.takeIf { it.isJsonObject }?.asJsonObject?.let(DeviceTool::from)
}

internal class DeviceToolLogin(private val row: JsonObject) {
    val session = row.toolString("session_id").orEmpty()
    val node = row.toolString("node_id").orEmpty()
    val tool = row.toolString("tool").orEmpty()
    val status = row.toolString("status").orEmpty().let { if (it == "succeeded") "completed" else it }
    val flow = row.toolString("flow").orEmpty()
    val expiry: Long? get() = row.toolString("expires_at")?.takeIf(expiryPattern::matches)?.let {
        runCatching { OffsetDateTime.parse(it).toInstant().toEpochMilli() }.getOrNull()
    }
    val validSession get() = sessionPattern.matches(session)
    val hasChallenge get() = row.has("auth_url") || row.has("user_code")
    val challenge get() = row.toolString("user_code")?.takeIf {
        status == "pending" && tool == "github" && flow == "device_code" &&
            row.toolString("auth_url") == githubAuthorizationPage && codePattern.matches(it)
    }
    val failure get() = DeviceToolFailure.http(200, row.toolString("error_code"))
    val tools get() = row.deviceTools()
}

internal enum class DeviceToolFailure(val code: String? = null) {
    Offline("DEVICE_TOOL_OFFLINE"), Busy("DEVICE_TOOL_BUSY"), Unavailable("DEVICE_TOOL_UNAVAILABLE"),
    Timeout("DEVICE_TOOL_TIMEOUT"), NotFound("DEVICE_TOOL_NOT_FOUND"), LoginNotFound("DEVICE_TOOL_LOGIN_NOT_FOUND"),
    Network("DEVICE_TOOL_NETWORK"),
    RateLimit("DEVICE_TOOL_RATE_LIMIT"),
    Auth("DEVICE_TOOL_AUTH"),
    NoCode("DEVICE_TOOL_NO_CODE"),
    LoginFailed("DEVICE_TOOL_LOGIN_FAILED"),
    Forbidden, Expired, Retry, Gateway;

    fun message(t: (String, String) -> String) = when (this) {
        Network -> t("无法连接 GitHub，请检查设备网络后重试。", "Can’t reach GitHub. Check the device’s network and try again.")
        RateLimit -> t("GitHub 请求过于频繁，请稍后重试。", "Too many GitHub requests. Try again later.")
        Auth -> t("GitHub 授权失败，请确认账号并重新授权。", "GitHub authorization failed. Check your account and authorize again.")
        NoCode -> t("GitHub 未发放设备码，可能已限流，请稍后重试。", "GitHub didn’t issue a code. You may have reached a request limit. Try again later.")
        LoginFailed -> t("GitHub 登录失败，请检查设备上的 GitHub CLI 后重试。", "GitHub sign-in failed. Check GitHub CLI on the device and try again.")
        Gateway -> t("服务端接口版本不匹配，请联系管理员更新网关。", "Server API mismatch. Ask your administrator to update the gateway.")
        Offline -> t("设备已离线，请在重新上线后重试。", "The device is offline. Try again when it’s online.")
        Busy -> t("工具正在处理另一项操作，请稍后重试。", "The tool is busy. Try again in a moment.")
        Unavailable -> t("此设备暂时无法操作该工具。", "This tool isn’t available on the device right now.")
        Timeout -> t("设备响应超时，请重试。", "The device took too long to respond. Try again.")
        NotFound -> t("未找到设备或工具。", "The device or tool is no longer available.")
        LoginNotFound -> t("此次登录已结束，请重新登录。", "This sign-in session has ended. Start again.")
        Forbidden -> t("无法操作此设备，请检查当前账号。", "You can’t manage this device. Check which account is signed in.")
        Expired -> t("设备码已过期，请重新登录。", "The code expired. Sign in again.")
        Retry -> t("操作未完成，请重试。", "Couldn’t complete the action. Try again.")
    }
    companion object {
        fun http(status: Int, code: String?): DeviceToolFailure {
            if (status == 401 || status == 403) return Forbidden
            val key = code?.take(80)?.substringBefore(':')
            if (key == "operation_not_found" || key == "route_not_found") return Gateway
            return entries.firstOrNull { it.code != null && it.code == key } ?: when (status) {
                404 -> NotFound
                502, 503 -> Unavailable
                504 -> Timeout
                else -> Retry
            }
        }
        fun from(e: Exception) = when (e) {
            is DeviceToolsException -> e.failure
            is ApiFailure -> http(e.status, e.body.toolString("code") ?: e.body.toolString("error"))
            is SocketTimeoutException -> Timeout
            else -> Retry
        }
    }
}
internal class DeviceToolsException(val failure: DeviceToolFailure) : Exception()

internal sealed class DeviceToolsRoute(val method: String) {
    data object ListTools : DeviceToolsRoute("GET")
    class Manage(val tool: String, val install: Boolean) : DeviceToolsRoute("POST")
    class Start(val tool: String) : DeviceToolsRoute("POST")
    class Status(val session: String) : DeviceToolsRoute("GET")
    class Cancel(val session: String) : DeviceToolsRoute("POST")
    class Disconnect(val tool: String) : DeviceToolsRoute("DELETE")
    fun path(node: String): String = "/api/v1/nodes/${enc(node)}/tools" + when (this) {
        ListTools -> ""
        is Manage -> "/${enc(tool)}/" + if (install) "install" else "uninstall"
        is Start -> "/${enc(tool)}/login/start"
        is Status -> "/login/${enc(session)}"
        is Cancel -> "/login/${enc(session)}/cancel"
        is Disconnect -> "/${enc(tool)}"
    }
}
internal interface DeviceToolsClient {
    suspend fun request(route: DeviceToolsRoute, node: String): JsonObject
    fun authorizePreview(session: String) {}
}

private val Node.canRestoreGitHubLogin get() = isCloud &&
    (tools.isEmpty() || tools.any { it.id == "github" && it.state == DeviceTool.State.LoggedOut })

/** Main-thread state; only start and best-effort cleanup outlive a dismissed presentation. */
internal class DeviceToolsController(
    private val scope: CoroutineScope,
    private val releaseScope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate),
    private val now: () -> Long = System::currentTimeMillis,
    private val monotonic: () -> Long = { System.nanoTime() / 1_000_000 }
) {
    class Context(val node: String, val read: () -> Node?, val client: suspend () -> DeviceToolsClient,
                  val apply: (List<DeviceTool>, bootstrap: Boolean) -> Unit, val signedIn: () -> Unit = {})
    enum class Dialog { Login, Disconnect }
    enum class Progress { Fetching, Confirming, Reconnecting }
    var progress by mutableStateOf(Progress.Fetching); private set
    var dialog by mutableStateOf<Dialog?>(null); private set
    var code by mutableStateOf<String?>(null); private set
    var failure by mutableStateOf<DeviceToolFailure?>(null); private set
    var disconnecting by mutableStateOf(false); private set
    var presentation by mutableStateOf<Any?>(null); private set

    private class Attempt(val context: Context, val tool: String, now: Long, monotonic: Long) {
        var deadline = now + 300_000
        val monotonicLimit = monotonic + 300_000
        var client: DeviceToolsClient? = null
        var session: String? = null
    }
    private var context: Context? = null
    private var attempt: Attempt? = null
    private var bootstrap: Job? = null
    private var didBootstrap = false
    private var poll: Job? = null
    private var timer: Job? = null
    private var disconnect: Job? = null
    private var foreground = true

    fun attach(id: Any, context: Context) {
        if (presentation === id) return
        detach()
        presentation = id; this.context = context; didBootstrap = false
        reconcile()
    }
    fun detach(id: Any? = null) {
        if (id != null && presentation !== id) return
        if (id != null && context?.read()?.isCloud == true) attempt?.session = null
        close(); bootstrap?.cancel(); bootstrap = null
        context = null; presentation = null
    }
    fun reconcile() {
        val context = context ?: return
        val id = presentation ?: return
        val node = context.read()?.takeIf { it.node_id == context.node && it.showsDeviceTools } ?: return detach()
        val pending = attempt
        if (pending != null && node.tools.any { it.id == pending.tool && it.state == DeviceTool.State.LoggedIn }) {
            succeed(pending)
            return
        }
        if (!node.online) {
            if (bootstrap?.isCancelled == false && pending == null) didBootstrap = false
            bootstrap?.cancel(); bootstrap = null
            if (dialog != Dialog.Login) close()
            if (pending != null) { poll?.cancel(); poll = null; code = null; progress = Progress.Reconnecting }
            return
        }
        if (foreground && pending != null && poll == null && check(pending)) {
            progress = if (pending.session == null) Progress.Fetching else Progress.Confirming
            schedule(pending, 0)
        }
        val restore = node.canRestoreGitHubLogin
        if (attempt != null || !restore && node.tools.isNotEmpty() || didBootstrap || !foreground) return
        didBootstrap = true
        bootstrap = scope.launch {
            try {
                val client = context.client()
                coroutineContext.ensureActive()
                if (restore) {
                    val result = try { DeviceToolLogin(client.request(DeviceToolsRoute.Status("current"), context.node)) }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { null }
                    coroutineContext.ensureActive()
                    val latest = context.read() ?: return@launch
                    if (presentation !== id || dialog != null || !latest.online || !latest.canRestoreGitHubLogin || latest.node_id != context.node) return@launch
                    if (result != null && (result.status == "pending" || result.status == "completed") && result.validSession && result.tool == "github" && result.node == context.node) {
                        val a = Attempt(context, result.tool, now(), monotonic())
                        a.client = client
                        attempt = a
                        progress = Progress.Confirming
                        dialog = Dialog.Login
                        accept(result, a)
                        return@launch
                    }
                    if (latest.tools.isNotEmpty()) return@launch
                }
                val value = client.request(DeviceToolsRoute.ListTools, context.node)
                coroutineContext.ensureActive()
                if (presentation === id && context.read()?.online == true && value.toolString("node_id") == context.node) {
                    value.deviceTools()?.let { context.apply(it, true) }
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* Tool status stays unknown. */ }
        }
    }
    fun setForeground(active: Boolean) {
        if (foreground == active) return
        foreground = active
        if (!active) {
            poll?.cancel(); poll = null; code = null
            if (attempt?.session != null) progress = Progress.Confirming
        } else reconcile()
    }
    fun begin(id: Any, tool: DeviceTool) {
        val context = context ?: return
        if (presentation !== id || dialog != null || !foreground) return
        val current = context.read()?.takeIf { it.online }?.tools?.firstOrNull { it.id == tool.id } ?: return
        bootstrap?.cancel(); bootstrap = null
        if (current.canDisconnect) dialog = Dialog.Disconnect
        else if (current.canSignIn) start(context, current.id)
    }
    fun retry(id: Any) {
        val context = context ?: return
        if (presentation !== id || !foreground || dialog != Dialog.Login || failure == null) return
        val current = context.read()?.takeIf { it.online }?.tools?.firstOrNull { it.canSignIn } ?: return
        start(context, current.id)
    }
    private fun start(context: Context, tool: String) {
        progress = Progress.Fetching; dialog = Dialog.Login; failure = null
        val a = Attempt(context, tool, now(), monotonic())
        attempt = a
        armTimer(a)
        releaseScope.launch {
            try {
                val client = context.client()
                if (attempt !== a) return@launch
                if (context.read()?.online != true) return@launch fail(DeviceToolFailure.Offline)
                if (!check(a)) return@launch
                a.client = client
                val response = DeviceToolLogin(client.request(DeviceToolsRoute.Start(tool), context.node))
                if (attempt === a) accept(response, a)
                else if (matches(response, a) && response.status == "pending") release(a, response.session)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) { if (attempt === a) fail(DeviceToolFailure.from(e)) }
        }
    }
    private fun matches(response: DeviceToolLogin, a: Attempt) = response.validSession && response.node == a.context.node &&
        response.tool == a.tool && (a.session == null || response.session == a.session)

    private fun accept(response: DeviceToolLogin, a: Attempt) {
        if (attempt !== a) return
        if (!matches(response, a)) return fail(DeviceToolFailure.Retry)
        if (response.status == "pending") a.session = response.session
        if (a.context.read()?.let { it.node_id == a.context.node && it.showsDeviceTools } != true) return detach()
        if (!check(a, requireOnline = false)) return
        val expiry = response.expiry
        if (response.flow != "device_code" || expiry == null || (response.hasChallenge && response.challenge == null)) return fail(DeviceToolFailure.Retry)
        when (response.status) {
            "completed" -> {
                val tools = response.tools?.takeIf { rows -> rows.any { it.id == a.tool && it.state == DeviceTool.State.LoggedIn } }
                    ?: return fail(DeviceToolFailure.Retry)
                succeed(a, tools)
            }
            "expired" -> fail(DeviceToolFailure.Expired)
            "failed" -> fail(response.failure)
            "canceled" -> fail(DeviceToolFailure.Retry)
            "pending" -> {
                a.deadline = minOf(a.deadline, expiry)
                armTimer(a)
                if (!check(a)) return
                if (progress == Progress.Reconnecting) progress = Progress.Confirming
                code = response.challenge.takeIf { foreground }
                if (foreground) schedule(a, if (code == null) 600 else 1_800)
            }
            else -> fail(DeviceToolFailure.Retry)
        }
    }
    private fun check(a: Attempt, requireOnline: Boolean = true): Boolean {
        if (attempt !== a) return false
        if (requireOnline && a.context.read()?.online != true) { poll = null; code = null; progress = Progress.Reconnecting; return false }
        if (now() >= a.deadline || monotonic() >= a.monotonicLimit) { fail(DeviceToolFailure.Expired); return false }
        return true
    }
    private fun schedule(a: Attempt, wait: Long) {
        val session = a.session ?: return
        val client = a.client ?: return
        poll = scope.launch(start = CoroutineStart.LAZY) {
            try {
                delay(wait)
                if (!check(a)) return@launch
                val response = DeviceToolLogin(client.request(DeviceToolsRoute.Status(session), a.context.node))
                if (response.status != "completed") coroutineContext.ensureActive()
                accept(response, a)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                coroutineContext.ensureActive()
                if (attempt !== a) return@launch
                val reason = DeviceToolFailure.from(e)
                if (e is java.io.IOException || reason in listOf(DeviceToolFailure.Offline, DeviceToolFailure.Timeout, DeviceToolFailure.Unavailable)) {
                    code = null; progress = Progress.Reconnecting
                    schedule(a, 2_000)
                } else fail(reason)
            }
        }
        poll?.start()
    }
    private fun armTimer(a: Attempt) {
        timer?.cancel()
        timer = scope.launch {
            delay(minOf(a.deadline - now(), a.monotonicLimit - monotonic()).coerceAtLeast(0))
            if (attempt === a) fail(DeviceToolFailure.Expired)
        }
    }
    private fun release(a: Attempt, session: String) {
        val client = a.client ?: return
        releaseScope.launch { runCatching { client.request(DeviceToolsRoute.Cancel(session), a.context.node) } }
    }
    private fun succeed(a: Attempt, tools: List<DeviceTool>? = null) {
        a.session = null
        close()
        if (tools != null) a.context.apply(tools, false)
        a.context.signedIn()
    }
    private fun invalidate() {
        val prior = attempt; attempt = null
        code = null; poll?.cancel(); poll = null; timer?.cancel(); timer = null
        prior?.session?.let { release(prior, it) }
    }
    private fun fail(error: DeviceToolFailure) { invalidate(); failure = error }
    fun close(id: Any? = null) {
        if (id != null && presentation !== id) return
        if (dialog == Dialog.Login) bootstrap = null
        invalidate(); disconnect?.cancel(); disconnect = null; disconnecting = false; dialog = null; failure = null
    }
    fun confirmDisconnect(id: Any) {
        val context = context ?: return
        if (presentation !== id || !foreground || dialog != Dialog.Disconnect || disconnecting) return
        val tool = context.read()?.takeIf { it.online }?.tools?.firstOrNull { it.canDisconnect } ?: return
        change(id, context, DeviceToolsRoute.Disconnect(tool.id))
    }
    fun manage(id: Any, tool: DeviceTool, install: Boolean) {
        val context = context ?: return
        if (presentation !== id || !foreground || dialog != null || disconnecting || !tool.manageable) return
        if (context.read()?.takeIf { it.online }?.tools?.contains(tool) != true) return
        change(id, context, DeviceToolsRoute.Manage(tool.id, install))
    }
    private fun change(id: Any, context: Context, route: DeviceToolsRoute) {
        bootstrap?.cancel()
        val previous = context.read()?.tools
        failure = null; disconnecting = true
        disconnect = scope.launch {
            try {
                val client = context.client()
                coroutineContext.ensureActive()
                if (context.read()?.online != true) throw DeviceToolsException(DeviceToolFailure.Offline)
                val value = client.request(route, context.node)
                coroutineContext.ensureActive()
                if (presentation !== id || context.read()?.online != true) return@launch
                val tools = value.deviceTools()?.takeIf { value.toolString("node_id") == context.node }
                    ?: throw DeviceToolsException(DeviceToolFailure.Retry)
                close(); if (context.read()?.tools == previous) context.apply(tools, false)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) { if (presentation === id) { failure = DeviceToolFailure.from(e); disconnecting = false } }
        }
    }
    fun copyCode(id: Any, copy: (String) -> Unit) {
        val a = attempt ?: return
        if (presentation === id && foreground && check(a)) code?.let(copy)
    }
    fun openAuthorization(id: Any, preview: Boolean, open: () -> Unit) {
        val a = attempt ?: return
        if (presentation !== id || !foreground || !check(a) || code == null) return
        if (preview) {
            a.session?.let { a.client?.authorizePreview(it) }
            poll?.cancel(); schedule(a, 0)
        } else open()
    }
}

/** The preview advances only in response to the explicit authorization action; no browser or network. */
internal class PreviewDeviceTools(
    private val find: (String) -> Node?, private val update: (String, List<DeviceTool>) -> Unit
) {
    private data class Attempt(val node: String, val expires: Instant, var authorized: Boolean = false)
    private val sessions = mutableMapOf<String, Attempt>()
    @Synchronized fun authorize(session: String) { sessions[session]?.authorized = true }
    @Synchronized fun request(route: DeviceToolsRoute, id: String): JsonObject {
        val node = find(id)?.takeIf { it.showsDeviceTools } ?: throw ApiFailure(404, json("code" to "DEVICE_TOOL_NOT_FOUND"))
        fun receipt(tools: List<DeviceTool>) = json("node_id" to id, "tools" to tools)
        fun login(session: String, a: Attempt, status: String, code: Boolean = false, tools: List<DeviceTool>? = null) = json(
            "session_id" to session, "node_id" to id, "tool" to "github", "status" to status, "flow" to "device_code", "expires_at" to a.expires.toString()
        ).apply {
            if (code) { addProperty("auth_url", githubAuthorizationPage); addProperty("user_code", "DEMO-390A") }
            if (tools != null) add("tools", gson.toJsonTree(tools))
        }
        fun state(value: DeviceTool.State) = listOf(DeviceTool.preview(value)).also { update(id, it) }
        fun unavailable(): Nothing = throw ApiFailure(409, json("code" to "DEVICE_TOOL_UNAVAILABLE"))
        return when (route) {
            DeviceToolsRoute.ListTools -> receipt(node.tools)
            is DeviceToolsRoute.Manage -> {
                if (route.tool != "github") unavailable()
                sessions.entries.removeAll { it.value.node == id }
                receipt(state(if (route.install) DeviceTool.State.LoggedOut else DeviceTool.State.NotInstalled))
            }
            is DeviceToolsRoute.Disconnect -> {
                if (route.tool != "github" || node.tools.none { it.canDisconnect }) unavailable()
                receipt(state(DeviceTool.State.LoggedOut))
            }
            is DeviceToolsRoute.Start -> {
                if (route.tool != "github" || node.tools.none { it.canSignIn }) unavailable()
                sessions.entries.removeAll { it.value.expires <= Instant.now() }
                if (sessions.values.any { it.node == id }) throw ApiFailure(409, json("code" to "DEVICE_TOOL_BUSY"))
                val session = UUID.randomUUID().toString().replace("-", "")
                val a = Attempt(id, Instant.now().plusSeconds(300))
                sessions[session] = a
                login(session, a, "pending")
            }
            is DeviceToolsRoute.Status, is DeviceToolsRoute.Cancel -> {
                val session = if (route is DeviceToolsRoute.Status) route.session else (route as DeviceToolsRoute.Cancel).session
                val a = sessions[session]?.takeIf { it.node == id } ?: throw ApiFailure(404, json("code" to "DEVICE_TOOL_LOGIN_NOT_FOUND"))
                when {
                    route is DeviceToolsRoute.Cancel -> { sessions.remove(session); login(session, a, "canceled") }
                    a.expires <= Instant.now() -> { sessions.remove(session); login(session, a, "expired") }
                    a.authorized -> { sessions.remove(session); login(session, a, "completed", tools = state(DeviceTool.State.LoggedIn)) }
                    else -> login(session, a, "pending", code = true)
                }
            }
        }
    }
}
