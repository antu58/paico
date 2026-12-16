package com.paico.mobile

import android.os.Bundle
import androidx.test.runner.AndroidJUnitRunner

/** Fail closed before any test, fixture, or Activity can mutate app data. */
class IsolatedAndroidJUnitRunner : AndroidJUnitRunner() {
    override fun onCreate(arguments: Bundle?) {
        check(BuildConfig.UI_TEST_STORAGE && targetContext.packageName == EXPECTED_UI_TEST_APP_ID) {
            "Instrumentation must target $EXPECTED_UI_TEST_APP_ID, never the user's app."
        }
        super.onCreate(arguments)
    }
}
