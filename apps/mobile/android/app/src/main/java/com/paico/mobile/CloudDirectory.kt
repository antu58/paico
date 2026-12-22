package com.paico.mobile

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope

internal data class CloudOption(val account: CloudAccount, val model: CloudModel) {
    fun matches(value: CloudSelection?) = account.id == value?.account_id && model.id == value.model
    fun label(options: List<CloudOption>): String {
        val same = options.filter { it.model.id == model.id }
        if (same.size == 1) return model.id
        fun CloudAccount.label() = name.ifBlank { title.ifBlank { provider } }
        val duplicates = same.filter { it.account.label() == account.label() }.sortedBy { it.account.id }
        val suffix = if (duplicates.size > 1) " ${duplicates.indexOf(this) + 1}" else ""
        return "${model.id} · ${account.label()}$suffix"
    }
}

internal data class CloudDirectory(val options: List<CloudOption>, val incomplete: Boolean)

// Each picker is a fresh, cancellable read. A failing provider must not hide the others.
internal suspend fun Repository.directory(accounts: List<CloudAccount>, refresh: Boolean) = coroutineScope {
    val results = accounts.map { account ->
        async {
            try { cloudModels(account.id, refresh).map { CloudOption(account, it) } }
            catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { throw e }
            catch (_: Exception) { null }
        }
    }.awaitAll()
    CloudDirectory(results.filterNotNull().flatten(), results.any { it == null })
}
