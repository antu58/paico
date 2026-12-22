package com.paico.mobile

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
