package com.skiff.mobile

import org.junit.Assert.*
import org.junit.Test

class AuthUiStateTest {
    @Test fun stableAuthStateTagsDistinguishRestoringAndReadyScreens() {
        assertEquals("skiff-auth-state-restoring", authUiState(loading = true, signedIn = false).tag)
        assertEquals(AuthUiState.Restoring, authUiState(loading = true, signedIn = true))
        assertEquals("skiff-auth-state-signed-in", authUiState(loading = false, signedIn = true).tag)
        assertEquals("skiff-auth-state-signed-out", authUiState(loading = false, signedIn = false).tag)
        assertEquals(AuthUiState.RestoreRequired, authUiState(loading = false, signedIn = false, retryRestore = true))
    }
}
