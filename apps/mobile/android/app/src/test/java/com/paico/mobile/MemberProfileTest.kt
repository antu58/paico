package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class MemberProfileTest {
    private val member = Bot("member", "Coordinator", summary = "Plans delivery", skills = setOf("review"))
    private val skills = listOf(Skill("review", "Review", "Delivery checklist"),
        Skill("bootstrap", "sample-bootstrap", "Sample skill", builtin = true),
        Skill("qa", "Quality", "Release checks"))

    @Test fun skillsSearchAndDeltaExcludeBuiltinAndAllowEveryUserSkill() {
        assertEquals(listOf("review"), searchMemberSkills(skills, "delivery").map { it.id })
        assertTrue(searchMemberSkills(skills, "BOOTSTRAP").isEmpty())
        assertTrue(searchMemberSkills(skills, "missing").isEmpty())
        assertEquals(MemberSkillChanges(setOf("qa"), setOf("review")),
            memberSkillChanges(skills, setOf("review"), setOf("qa")))
        val secretary = member.copy(kind = "secretary", skills = setOf("bootstrap", "review"))
        assertEquals(MemberSkillChanges(setOf("qa"), setOf("review")),
            memberSkillChanges(skills, secretary.skills, setOf("qa", "invalid")))
        val personal = skills + Skill("personal-bootstrap", "sample-bootstrap")
        assertEquals(listOf("personal-bootstrap"), searchMemberSkills(personal, "bootstrap").map { it.id })
        assertEquals(MemberSkillChanges(emptySet(), setOf("personal-bootstrap")),
            memberSkillChanges(personal, setOf("personal-bootstrap", "bootstrap"), emptySet()))
    }

    @Test fun deletionPhraseMustMatchExactlyExceptForOuterWhitespace() {
        assertEquals("我确认删除协调员", memberDeletionPhrase("协调员", false))
        assertEquals("I confirm deleting Coordinator", memberDeletionPhrase("Coordinator", true))
        for (english in listOf(false, true)) {
            val phrase = memberDeletionPhrase(member.name, english)
            assertFalse(memberDeletionConfirmed("", member.name, english))
            assertFalse(memberDeletionConfirmed(phrase.lowercase() + "!", member.name, english))
            assertFalse(memberDeletionConfirmed(memberDeletionPhrase("Other", english), member.name, english))
            assertTrue(memberDeletionConfirmed("  $phrase  ", member.name, english))
        }
    }

    @Test fun memberDeletionPhaseKeepsTheDialogUntilDoneOrDismissed() {
        assertEquals(MemberDeletionPhase.Confirm, memberDeletionPhase(false, false, false))
        assertEquals(MemberDeletionPhase.Deleting, memberDeletionPhase(true, false, false))
        assertEquals(MemberDeletionPhase.Accepted, memberDeletionPhase(false, true, false))
        assertEquals(MemberDeletionPhase.Failed, memberDeletionPhase(false, false, true))
    }
}
