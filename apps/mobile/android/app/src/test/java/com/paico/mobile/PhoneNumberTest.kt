package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class PhoneNumberTest {
    @Test fun normalizesChinaAndInternationalNumbersForIdentity() {
        assertEquals("13800138000", normalizePhoneNumber("138 0013 8000", "CN"))
        assertEquals("13800138000", normalizePhoneNumber("+86 (138) 0013-8000", "US"))
        assertEquals("+447700900123", normalizePhoneNumber("07700 900123", "GB"))
        assertEquals("+39066982", normalizePhoneNumber("06 6982", "IT"))
        assertEquals("+6581234567", normalizePhoneNumber("8123-4567", "SG"))
        assertEquals("+14155550123", normalizePhoneNumber("+1 (415) 555-0123", "CN"))
        assertEquals("+4407700900123", normalizePhoneNumber("+4407700900123", "GB"))
    }

    @Test fun rejectsMalformedAndIncompleteNumbers() {
        listOf("", "12", "12800138000", "13800a38000", "+", "++8613800138000", "+00123456789",
            "+1234567890123456").forEach { input ->
            assertNull(normalizePhoneNumber(input, "CN"))
        }
    }

    @Test fun internationalPasteUpdatesThePickerAndKeepsSharedRegionWhenPossible() {
        assertEquals("7700900123" to "GB", phoneEntry("+44 7700 900123", "CN"))
        assertEquals("4155550123" to "US", phoneEntry("+1 (415) 555-0123", "CN"))
        assertEquals("6045550123" to "CA", phoneEntry("+1 (604) 555-0123", "CA"))
        assertEquals("+4407700900123" to "GB", phoneEntry("+4407700900123", "CN"))
    }

    @Test fun rejectedEditsAndBlurDoNotChangePhone() {
        val current = "13800138000"
        val changes = mutableListOf<Pair<String, String>>()
        fun edit(text: String) = applyPhoneEdit(current, "CN", text) { number, iso -> changes.add(number to iso) }
        for (input in listOf("\n", "\r", "\r\n", "1\r\n2")) {
            edit(current + input)
            edit(current) // BasicTextField can report the accepted text again on blur.
        }
        edit("+86 138 0013 8000")
        assertTrue(changes.isEmpty())
        edit("13800138001")
        edit("+44 13800138000")
        edit("")
        assertEquals(listOf("13800138001" to "CN", current to "GB", "" to "CN"), changes)
    }

    @Test fun phoneErrorsUsePhoneAndSmsWording() {
        assertEquals("Enter a valid phone number.", loginErrorText(
            ApiFailure(400, json("error" to "identifier must be a valid email address or phone number"), path = "/login/codes"),
            english = true, phone = true))
        assertEquals("短信发送失败，请检查手机号或稍后重试。", loginErrorText(
            ApiFailure(502, json("error" to "delivery_failed"), path = "/login/codes"),
            english = false, phone = true))
    }
}
