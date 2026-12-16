package com.paico.mobile

import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build

/** Reset persisted component overrides on upgrade. If Android delays delivery for
 * a force-stopped app, its previously active alias stays reachable with the same light icon. */
class LauncherEntryMigration : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_MY_PACKAGE_REPLACED) restoreDefaultLauncherEntry(context)
    }
}

internal fun restoreDefaultLauncherEntry(context: Context) {
    val manager = context.packageManager
    val reset = PackageManager.COMPONENT_ENABLED_STATE_DEFAULT
    val flags = PackageManager.DONT_KILL_APP or PackageManager.SYNCHRONOUS
    val entries = listOf("Indigo", "Dark", "Light")
        .map { ComponentName(context, MainActivity::class.java.name + it) }
        .filter { manager.getComponentEnabledSetting(it) != reset }
    if (entries.isEmpty()) return
    if (Build.VERSION.SDK_INT >= 33) {
        manager.setComponentEnabledSettings(entries.map { PackageManager.ComponentEnabledSetting(it, reset, flags) })
    } else {
        // Activate the default before retiring the legacy entries. DONT_KILL_APP
        // also lets older Android defer the launcher change notification.
        entries.forEach { manager.setComponentEnabledSetting(it, reset, flags) }
    }
}
