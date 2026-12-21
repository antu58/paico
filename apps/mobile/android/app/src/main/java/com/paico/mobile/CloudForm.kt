package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.ensureActive

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun CloudSheet(model: AppModel, title: String, close: () -> Unit, busy: Boolean = false,
                        closeTag: String = "cloud-close", provider: String? = null, back: (() -> Unit)? = null,
                        actions: @Composable RowScope.() -> Unit = {},
                        content: @Composable ColumnScope.() -> Unit) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val background = if (provider == "openai-codex") ProfileStyle.canvas else linear.floating
    ModalBottomSheet(onDismissRequest = close, sheetState = sheet, sheetGesturesEnabled = !busy,
        // Leave room for the fixed copy toast above the redirect form when the keyboard opens.
        modifier = if (provider == "openai-codex" && back != null) Modifier.padding(top = navigationBarHeight + 48.dp) else Modifier,
        containerColor = background, properties = ModalBottomSheetProperties(
            securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn,
            shouldDismissOnBackPress = !busy, shouldDismissOnClickOutside = !busy)) {
        if (back != null) androidx.activity.compose.BackHandler(onBack = back)
        ToastDialogHost()
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap()) {
            @Composable fun closeButton() = LinearIconAction("×", model.t("关闭", "Close"),
                Modifier.testTag(closeTag), enabled = !busy, onClick = close)
            LinearTopBar(title = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    EngineBrand(provider, Modifier.padding(end = 8.dp))
                    Text(title, style = if (provider == null) LocalTextStyle.current else MaterialTheme.typography.titleMedium)
                }
            }, containerColor = background, actions = {
                if (back != null) closeButton() else actions()
            }, navigationIcon = {
                if (back != null) LinearIconAction("‹", model.t("返回", "Back"), Modifier.testTag("cloud-back"), onClick = back)
                else closeButton()
            })
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(key(title) { rememberScrollState() }).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
        }
    }
}

@Composable
internal fun CloudForm(model: AppModel, title: String, close: () -> Unit, valid: Boolean, busy: Boolean,
                       save: () -> Unit, fields: @Composable ColumnScope.() -> Unit) {
    CloudSheet(model, title, close, busy, actions = {
        TextButton(save, Modifier.testTag("cloud-save"), enabled = valid && !busy) {
            if (busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
            else Text(model.t("保存", "Save"))
        }
    }, content = fields)
}

@Composable
internal fun CloudMenu(label: String, value: String?, tag: String, options: List<String>, enabled: Boolean = true, loading: Boolean = false,
                       accounts: List<CloudAccount> = emptyList(), account: CloudAccount? = null, choose: (Int) -> Unit) {
    val active = enabled && !loading && options.isNotEmpty()
    var expanded by remember(active, options) { mutableStateOf(false) }
    Box {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).background(linear.raised, LinearTokens.md)
            .testTag(tag).clickable(active) { expanded = true }.padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(label, color = linear.muted, style = MaterialTheme.typography.bodySmall)
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                EngineBrand(account?.takeUnless { it.key }?.provider, Modifier.padding(end = 6.dp))
                Text(value ?: "—", textAlign = TextAlign.End, color = if (active) linear.ink else linear.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (loading) CircularProgressIndicator(Modifier.size(16.dp), color = linear.muted, strokeWidth = 2.dp)
            else if (active) Text("⌄", color = linear.muted)
        }
        LinearDropdownMenu(expanded && active, { expanded = false }) {
            options.forEachIndexed { index, item ->
                val option = accounts.getOrNull(index)
                LinearDropdownItem(item, { expanded = false; choose(index) },
                    selected = if (option == null) value == item else account?.id == option.id,
                    leadingIcon = if (option == null || option.key) null else ({ EngineBrand(option.provider) }))
            }
        }
    }
}
