package com.skiff.mobile

/** Values must stay identical to the manifest and GLSL's st uniform. */
internal enum class SoftAvatarState(val shaderValue: Int) {
    Idle(0), Listening(1), Thinking(2), Working(3), Idea(4), Complete(5)
}

internal const val AVATAR_IDEA_MS = 1_200L
internal const val AVATAR_COMPLETE_MS = 2_500L

/** Short-lived UI feedback, tied to a turn ID rather than the conversation's broad running flag. */
internal data class AvatarTurnFeedback(
    val turnId: String,
    val firstTextAt: Long? = null,
    val terminal: String? = null,
    val endedAt: Long? = null
) {
    fun text(now: Long) = if (firstTextAt == null && terminal == null) copy(firstTextAt = now) else this
    fun end(outcome: String, now: Long) =
        if (terminal == null) copy(terminal = outcome, endedAt = now) else this
    fun expiry(now: Long): Long? = when {
        terminal == "completed" -> endedAt?.plus(AVATAR_COMPLETE_MS)
        terminal == null -> firstTextAt?.plus(AVATAR_IDEA_MS)
        else -> null
    }?.takeIf { it > now }
}

internal fun softAvatarState(
    pendingSend: Boolean, needsYou: Boolean, activeTurnId: String?,
    liveText: Boolean, workerRunning: Boolean, feedback: AvatarTurnFeedback?, now: Long
): SoftAvatarState {
    val active = activeTurnId?.takeUnless { feedback?.turnId == it && feedback.terminal != null }
    if (active != null) {
        if (liveText) {
            val first = feedback?.takeIf { it.turnId == active }?.firstTextAt
            return if (first != null && now - first < AVATAR_IDEA_MS) SoftAvatarState.Idea else SoftAvatarState.Working
        }
        return SoftAvatarState.Thinking
    }
    if (pendingSend) return SoftAvatarState.Listening
    if (feedback?.terminal == "completed" && feedback.endedAt != null &&
        now - feedback.endedAt < AVATAR_COMPLETE_MS) return SoftAvatarState.Complete
    if (workerRunning) return SoftAvatarState.Working
    return if (needsYou) SoftAvatarState.Listening else SoftAvatarState.Idle
}
