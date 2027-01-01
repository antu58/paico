package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import java.text.Collator
import java.text.Normalizer
import java.util.Locale

internal const val DEFAULT_PHONE_REGION = "CN"

private val chinaMobile = Regex("1[3-9][0-9]{9}")
private val internationalPhone = Regex("[+][1-9][0-9]{7,14}")
private val phoneSeparators = Regex("[ ()-]")
private val diacritics = Regex("[\\p{M}]")

private data class CallingRegion(val iso: String, val prefix: String, val hasNationalTrunk: Boolean) {
    fun name(locale: Locale): String = Locale.Builder().setRegion(iso).build().getDisplayCountry(locale)
}

// Geographic country calling codes from Google's libphonenumber metadata (Apache-2.0).
// A dialing code describes the number format; Identity decides whether it can send an SMS.
private val callingRegions = """
AC:247 AD:376 AE:971:0 AF:93:0 AG:1 AI:1 AL:355:0 AM:374:0 AO:244 AR:54:0 AS:1 AT:43:0 AU:61:0 AW:297
AX:358:0 AZ:994:0 BA:387:0 BB:1 BD:880:0 BE:32:0 BF:226 BG:359:0 BH:973 BI:257 BJ:229 BL:590:0 BM:1 BN:673
BO:591:0 BQ:599 BR:55:0 BS:1 BT:975 BW:267 BY:375 BZ:501 CA:1 CC:61:0 CD:243:0 CF:236 CG:242 CH:41:0 CI:225
CK:682 CL:56 CM:237 CN:86 CO:57:0 CR:506 CU:53:0 CV:238 CW:599 CX:61:0 CY:357 CZ:420 DE:49:0 DJ:253 DK:45
DM:1 DO:1 DZ:213:0 EC:593:0 EE:372 EG:20:0 EH:212:0 ER:291:0 ES:34 ET:251:0 FI:358:0 FJ:679 FK:500 FM:691
FO:298 FR:33:0 GA:241 GB:44:0 GD:1 GE:995:0 GF:594:0 GG:44:0 GH:233:0 GI:350 GL:299 GM:220 GN:224 GP:590:0
GQ:240 GR:30 GT:502 GU:1 GW:245 GY:592 HK:852 HN:504 HR:385:0 HT:509 HU:36 ID:62:0 IE:353:0 IL:972:0 IM:44:0
IN:91:0 IO:246 IQ:964:0 IR:98:0 IS:354 IT:39 JE:44:0 JM:1 JO:962:0 JP:81:0 KE:254:0 KG:996:0 KH:855:0
KI:686:0 KM:269 KN:1 KP:850:0 KR:82:0 KW:965 KY:1 KZ:7 LA:856:0 LB:961:0 LC:1 LI:423:0 LK:94:0 LR:231:0
LS:266 LT:370:0 LU:352 LV:371 LY:218:0 MA:212:0 MC:377:0 MD:373:0 ME:382:0 MF:590:0 MG:261:0 MH:692 MK:389:0
ML:223 MM:95:0 MN:976:0 MO:853 MP:1 MQ:596:0 MR:222 MS:1 MT:356 MU:230 MV:960 MW:265:0 MX:52 MY:60:0 MZ:258
NA:264:0 NC:687 NE:227 NF:672 NG:234:0 NI:505 NL:31:0 NO:47 NP:977:0 NR:674 NU:683 NZ:64:0 OM:968 PA:507
PE:51:0 PF:689 PG:675 PH:63:0 PK:92:0 PL:48 PM:508:0 PR:1 PS:970:0 PT:351 PW:680 PY:595:0 QA:974 RE:262:0
RO:40:0 RS:381:0 RU:7 RW:250:0 SA:966:0 SB:677 SC:248 SD:249:0 SE:46:0 SG:65 SH:290 SI:386:0 SJ:47 SK:421:0
SL:232:0 SM:378 SN:221 SO:252:0 SR:597 SS:211:0 ST:239 SV:503 SX:1 SY:963:0 SZ:268 TA:290 TC:1 TD:235 TG:228
TH:66:0 TJ:992 TK:690 TL:670 TM:993 TN:216 TO:676 TR:90:0 TT:1 TV:688 TW:886:0 TZ:255:0 UA:380:0 UG:256:0
US:1 UY:598:0 UZ:998 VA:39 VC:1 VE:58:0 VG:1 VI:1 VN:84:0 VU:678 WF:681 WS:685 XK:383:0 YE:967:0 YT:262:0
ZA:27:0 ZM:260:0 ZW:263:0
""".trim().split(Regex("\\s+")).map { entry ->
    val parts = entry.split(':')
    CallingRegion(parts[0], "+" + parts[1], parts.size == 3)
}
private val callingRegionsByIso = callingRegions.associateBy { it.iso }
private val preferredSharedRegions = listOf("US", "RU", "IT", "GB", "AU", "MA", "FI", "GP")
private val callingPrefixes = (preferredSharedRegions.map(callingRegionsByIso::getValue) + callingRegions)
    .distinctBy { it.prefix }.sortedByDescending { it.prefix.length }

private fun compactPhone(value: String): String = value.trim().replace(phoneSeparators, "")

internal fun normalizePhoneNumber(value: String, region: String): String? {
    val compact = compactPhone(value)
    val selected = callingRegionsByIso.getValue(region)
    val national = if (selected.hasNationalTrunk) compact.removePrefix("0") else compact
    val full = if (compact.startsWith("+")) compact else selected.prefix + national
    if (full.startsWith("+86")) return full.removePrefix("+86").takeIf(chinaMobile::matches)
    return full.takeIf(internationalPhone::matches)
}

internal fun phoneEntry(value: String, currentRegion: String): Pair<String, String> {
    val compact = compactPhone(value)
    if (!internationalPhone.matches(compact)) return value to currentRegion
    val current = callingRegionsByIso.getValue(currentRegion)
    val region = if (compact.startsWith(current.prefix)) current
        else callingPrefixes.firstOrNull { compact.startsWith(it.prefix) }
    if (region == null) return value to currentRegion
    val national = compact.removePrefix(region.prefix)
    // Keep an explicitly pasted international number intact if the local form would alter it.
    return if (region.hasNationalTrunk && national.startsWith("0")) value to region.iso else national to region.iso
}

internal fun applyPhoneEdit(value: String, region: String, text: String, onChange: (String, String) -> Unit) {
    if ('\n' in text || '\r' in text) return
    val (number, iso) = phoneEntry(text, region)
    // After a rejected edit, BasicTextField can report the accepted value again on blur.
    if (number != value || iso != region) onChange(number, iso)
}

private fun phoneSearch(text: String): String = Normalizer.normalize(text.trim(), Normalizer.Form.NFD)
    .replace(diacritics, "").lowercase(Locale.ROOT)

@Composable
internal fun PhoneNumberField(
    model: AppModel,
    value: String,
    region: String,
    onChange: (number: String, region: String) -> Unit,
    enabled: Boolean,
    label: String,
    isError: Boolean = false
) {
    val current = callingRegionsByIso.getValue(region)
    val locale = if (model.display.english()) Locale.ENGLISH else Locale.SIMPLIFIED_CHINESE
    val pickerTitle = model.t("国家或地区区号", "Country or region code")
    var pickerOpen by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(label, style = LinearTokens.buttonLabel, color = linear.ink)
        Row(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            LinearSecondaryButton(
                onClick = { pickerOpen = true }, style = SecondaryStyle.Selector,
                modifier = Modifier.heightIn(min = 48.dp).testTag("phone-region-code")
                    .semantics { contentDescription = "$pickerTitle: ${current.name(locale)} ${current.prefix}" },
                enabled = enabled,
                contentPadding = PaddingValues(horizontal = 10.dp)
            ) {
                Text(current.prefix)
                Spacer(Modifier.width(5.dp))
                LinearChevronDown(color = linear.secondary, size = 11.dp)
            }
            LinearInput(
                value = value,
                onValueChange = { text -> applyPhoneEdit(value, region, text, onChange) },
                modifier = Modifier.weight(1f).heightIn(min = 48.dp).testTag("phone-number")
                    .semantics { contentDescription = label },
                enabled = enabled,
                // Wrap long numbers instead of leaving the first digits scrolled off after blur.
                singleLine = false,
                isError = isError,
                containerColor = linear.canvas,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Phone, imeAction = ImeAction.Done)
            )
        }
    }
    if (pickerOpen) PhoneRegionDialog(model, current, locale, pickerTitle, onClose = { pickerOpen = false }) { choice ->
        if (choice != current) onChange(value, choice.iso)
        pickerOpen = false
    }
}

@Composable
private fun PhoneRegionDialog(
    model: AppModel,
    current: CallingRegion,
    locale: Locale,
    title: String,
    onClose: () -> Unit,
    onSelect: (CallingRegion) -> Unit
) {
    var query by remember { mutableStateOf("") }
    val localized = remember(locale) {
        val order = Collator.getInstance(locale)
        callingRegions.map { it to it.name(locale) }.sortedWith { left, right -> order.compare(left.second, right.second) }
    }
    val term = phoneSearch(query)
    val matches = remember(localized, term, current) {
        if (term.isEmpty()) localized.sortedBy { it.first != current }
        else localized.filter { (region, name) ->
            phoneSearch(name).contains(term) || phoneSearch(region.name(Locale.ENGLISH)).contains(term) ||
                region.iso.lowercase(Locale.ROOT) == term || region.prefix.removePrefix("+").startsWith(term.removePrefix("+"))
        }
    }
    val searchLabel = model.t("搜索国家、地区或区号", "Search country, region, or code")
    LinearDialog(
        onDismissRequest = onClose,
        title = { Text(title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                LinearInput(
                    value = query,
                    onValueChange = { query = it },
                    modifier = Modifier.fillMaxWidth().testTag("phone-region-search")
                        .semantics { contentDescription = searchLabel },
                    placeholder = { Text(searchLabel) },
                    singleLine = true
                )
                if (matches.isEmpty()) {
                    Text(model.t("没有匹配的国家或地区", "No matching countries or regions"), color = linear.secondary)
                }
                key(term) {
                    LazyColumn(Modifier.heightIn(max = 248.dp)) {
                        items(matches, key = { it.first.iso }) { (region, name) ->
                            val selected = current == region
                            Row(
                                Modifier.fillMaxWidth().heightIn(min = 44.dp).clip(LinearTokens.md)
                                    .background(if (selected) linear.selected else linear.floating)
                                    .selectable(selected, role = Role.RadioButton) { onSelect(region) }
                                    .testTag("phone-region-${region.iso}")
                                    .padding(horizontal = 10.dp, vertical = 7.dp),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text(name, Modifier.weight(1f), color = linear.ink)
                                Text(region.prefix, color = linear.secondary, style = LinearTokens.mono)
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {},
        dismissButton = { LinearTextButton(onClose) { Text(model.t("取消", "Cancel")) } }
    )
}
