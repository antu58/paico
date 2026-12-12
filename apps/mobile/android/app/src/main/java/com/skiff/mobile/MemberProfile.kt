package com.skiff.mobile

/** Only explicitly edited fields are patched, including an intentionally empty summary. */
internal data class MemberProfileDraft(val name: String? = null, val summary: String? = null) {
    fun applyTo(member: Bot) = member.copy(name = name?.trim() ?: member.name, summary = summary?.trim() ?: member.summary)
    fun valid(member: Bot): Boolean = applyTo(member).let {
        it.name.isNotBlank() && it.name.length <= 60 && it.summary.length <= 120
    }
    fun afterSaving(saved: MemberProfileDraft) = MemberProfileDraft(
        name.takeUnless { it == saved.name }, summary.takeUnless { it == saved.summary }
    )
    val empty get() = name == null && summary == null
}

internal data class MemberSkillChanges(val add: Set<String>, val remove: Set<String>) {
    val empty get() = add.isEmpty() && remove.isEmpty()
}

internal fun memberSkillChanges(skills: List<Skill>, baseline: Set<String>, chosen: Set<String>): MemberSkillChanges {
    val available = skills.filterNot { it.builtin }.map { it.id }.toSet()
    return MemberSkillChanges((chosen - baseline).intersect(available), (baseline - chosen).intersect(available))
}

internal fun searchMemberSkills(skills: List<Skill>, query: String): List<Skill> {
    return skills.filterNot { it.builtin }.filter { it.matches(query) }.sortedBy { it.name.lowercase(java.util.Locale.ROOT) }
}

internal fun memberDeletionPhrase(name: String, english: Boolean) =
    if (english) "I confirm deleting $name" else "我确认删除$name"

internal fun memberDeletionConfirmed(input: String, name: String, english: Boolean) =
    input.trim() == memberDeletionPhrase(name, english)

internal enum class MemberDeletionPhase { Confirm, Deleting, Accepted, Failed }
internal fun memberDeletionPhase(submitting: Boolean, succeeded: Boolean, failed: Boolean) = when {
    succeeded -> MemberDeletionPhase.Accepted
    submitting -> MemberDeletionPhase.Deleting
    failed -> MemberDeletionPhase.Failed
    else -> MemberDeletionPhase.Confirm
}
