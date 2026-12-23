package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.SecureFlagPolicy

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun DeviceSheet(model: AppModel, title: String, close: () -> Unit, busy: Boolean = false, closeTag: String,
                        content: @Composable ColumnScope.() -> Unit) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val background = linear.floating
    ModalBottomSheet(onDismissRequest = close, sheetState = sheet, sheetGesturesEnabled = !busy,
        containerColor = background, properties = ModalBottomSheetProperties(
            securePolicy = if (model.preview) SecureFlagPolicy.Inherit else SecureFlagPolicy.SecureOn,
            shouldDismissOnBackPress = !busy, shouldDismissOnClickOutside = !busy)) {
        ToastDialogHost()
        Column(Modifier.fillMaxWidth().imePadding().dismissKeyboardOnBlankTap()) {
            LinearTopBar(title = { Text(title) }, containerColor = background, navigationIcon = {
                LinearIconAction("×", model.t("关闭", "Close"), Modifier.testTag(closeTag), enabled = !busy, onClick = close)
            })
            Column(Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(key(title) { rememberScrollState() }).padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
        }
    }
}
