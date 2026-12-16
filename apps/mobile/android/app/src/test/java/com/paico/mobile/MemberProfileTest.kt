package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class MemberProfileTest {
    private val member = Bot("member", "Project lead", summary = "Plans delivery", skills = setOf("review"))
    private val skills = listOf(Skill("review", "Review", "Delivery checklist"),
        Skill("bootstrap", "project-bootstrap", "Create projects", builtin = true),
        Skill("qa", "Quality", "Release checks"))

    @Test fun dirtyFieldsAreTrimmedValidatedAndDoNotOverwriteRemoteUpdates() {
        val draft = MemberProfileDraft(name = " Updated ")
        val remote = member.copy(summary = "Changed elsewhere", skills = setOf("qa"))
        val updated = draft.applyTo(remote)
        assertEquals("Updated", updated.name)
        assertEquals("Changed elsewhere", updated.summary)
        assertEquals(setOf("qa"), updated.skills)
        assertTrue(draft.valid(remote))
        assertFalse(MemberProfileDraft(name = "  ").valid(member))
        assertFalse(MemberProfileDraft(name = "a".repeat(61)).valid(member))
        assertFalse(MemberProfileDraft(summary = "a".repeat(121)).valid(member))
        assertEquals("", MemberProfileDraft(summary = "").applyTo(member).summary)
        val typedDuringSave = MemberProfileDraft(name = "Another edit", summary = "New intro")
        assertEquals(typedDuringSave, typedDuringSave.afterSaving(draft))
        assertTrue(draft.afterSaving(draft).empty)
    }

    @Test fun skillsSearchAndDeltaExcludeBuiltinAndAllowEveryUserSkill() {
        assertEquals(listOf("review"), searchMemberSkills(skills, "delivery").map { it.id })
        assertTrue(searchMemberSkills(skills, "BOOTSTRAP").isEmpty())
        assertTrue(searchMemberSkills(skills, "missing").isEmpty())
        assertEquals(MemberSkillChanges(setOf("qa"), setOf("review")),
            memberSkillChanges(skills, setOf("review"), setOf("qa")))
        val secretary = member.copy(kind = "secretary", skills = setOf("bootstrap", "review"))
        assertEquals(MemberSkillChanges(setOf("qa"), setOf("review")),
            memberSkillChanges(skills, secretary.skills, setOf("qa", "invalid")))
        val personal = skills + Skill("personal-bootstrap", "project-bootstrap")
        assertEquals(listOf("personal-bootstrap"), searchMemberSkills(personal, "bootstrap").map { it.id })
        assertEquals(MemberSkillChanges(emptySet(), setOf("personal-bootstrap")),
            memberSkillChanges(personal, setOf("personal-bootstrap", "bootstrap"), emptySet()))
    }

    @Test fun deletionPhraseMustMatchExactlyExceptForOuterWhitespace() {
        assertEquals("我确认删除项目负责人", memberDeletionPhrase("项目负责人", false))
        assertEquals("I confirm deleting Project lead", memberDeletionPhrase("Project lead", true))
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
