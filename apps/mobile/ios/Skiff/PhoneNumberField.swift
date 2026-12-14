import SwiftUI

struct CodeCountdown<Content: View>: View {
    let deadline: Date
    @ViewBuilder let content: (Int) -> Content

    var body: some View {
        if deadline > .now {
            TimelineView(.periodic(from: .now, by: 1)) { timeline in
                content(max(0, Int(ceil(deadline.timeIntervalSince(timeline.date)))))
            }
        } else {
            content(0)
        }
    }
}

struct PhoneRegion: Identifiable, Equatable {
    let id: String
    let code: String
    var stripsTrunkPrefix = false

    var prefix: String { "+" + code }

    func name(in locale: Locale) -> String {
        locale.localizedString(forRegionCode: id) ?? id
    }

    static let china = PhoneRegion(id: "CN", code: "86")

    // Geographic calling codes from Google's libphonenumber metadata.
    static let all: [PhoneRegion] = """
    AC:247 AD:376 AE:971:0 AF:93:0 AG:1 AI:1 AL:355:0 AM:374:0 AO:244 AR:54:0 AS:1 AT:43:0 AU:61:0 AW:297 AX:358:0 AZ:994:0
    BA:387:0 BB:1 BD:880:0 BE:32:0 BF:226 BG:359:0 BH:973 BI:257 BJ:229 BL:590:0 BM:1 BN:673 BO:591:0 BQ:599 BR:55:0 BS:1
    BT:975 BW:267 BY:375 BZ:501 CA:1 CC:61:0 CD:243:0 CF:236 CG:242 CH:41:0 CI:225 CK:682 CL:56 CM:237 CN:86 CO:57:0
    CR:506 CU:53:0 CV:238 CW:599 CX:61:0 CY:357 CZ:420 DE:49:0 DJ:253 DK:45 DM:1 DO:1 DZ:213:0 EC:593:0 EE:372 EG:20:0
    EH:212:0 ER:291:0 ES:34 ET:251:0 FI:358:0 FJ:679 FK:500 FM:691 FO:298 FR:33:0 GA:241 GB:44:0 GD:1 GE:995:0 GF:594:0 GG:44:0
    GH:233:0 GI:350 GL:299 GM:220 GN:224 GP:590:0 GQ:240 GR:30 GT:502 GU:1 GW:245 GY:592 HK:852 HN:504 HR:385:0 HT:509
    HU:36 ID:62:0 IE:353:0 IL:972:0 IM:44:0 IN:91:0 IO:246 IQ:964:0 IR:98:0 IS:354 IT:39 JE:44:0 JM:1 JO:962:0 JP:81:0 KE:254:0
    KG:996:0 KH:855:0 KI:686:0 KM:269 KN:1 KP:850:0 KR:82:0 KW:965 KY:1 KZ:7 LA:856:0 LB:961:0 LC:1 LI:423:0 LK:94:0 LR:231:0
    LS:266 LT:370:0 LU:352 LV:371 LY:218:0 MA:212:0 MC:377:0 MD:373:0 ME:382:0 MF:590:0 MG:261:0 MH:692 MK:389:0 ML:223 MM:95:0 MN:976:0
    MO:853 MP:1 MQ:596:0 MR:222 MS:1 MT:356 MU:230 MV:960 MW:265:0 MX:52 MY:60:0 MZ:258 NA:264:0 NC:687 NE:227 NF:672
    NG:234:0 NI:505 NL:31:0 NO:47 NP:977:0 NR:674 NU:683 NZ:64:0 OM:968 PA:507 PE:51:0 PF:689 PG:675 PH:63:0 PK:92:0 PL:48
    PM:508:0 PR:1 PS:970:0 PT:351 PW:680 PY:595:0 QA:974 RE:262:0 RO:40:0 RS:381:0 RU:7 RW:250:0 SA:966:0 SB:677 SC:248 SD:249:0
    SE:46:0 SG:65 SH:290 SI:386:0 SJ:47 SK:421:0 SL:232:0 SM:378 SN:221 SO:252:0 SR:597 SS:211:0 ST:239 SV:503 SX:1 SY:963:0
    SZ:268 TA:290 TC:1 TD:235 TG:228 TH:66:0 TJ:992 TK:690 TL:670 TM:993 TN:216 TO:676 TR:90:0 TT:1 TV:688 TW:886:0
    TZ:255:0 UA:380:0 UG:256:0 US:1 UY:598:0 UZ:998 VA:39 VC:1 VE:58:0 VG:1 VI:1 VN:84:0 VU:678 WF:681 WS:685 XK:383:0
    YE:967:0 YT:262:0 ZA:27:0 ZM:260:0 ZW:263:0
    """.split(whereSeparator: \.isWhitespace).compactMap { entry in
        let pair = entry.split(separator: ":")
        guard pair.count >= 2 else { return nil }
        return PhoneRegion(id: String(pair[0]), code: String(pair[1]), stripsTrunkPrefix: pair.count == 3)
    }

    static func parts(_ value: String, preferred: PhoneRegion = .china) -> (region: PhoneRegion, number: String)? {
        let value = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard value.hasPrefix("+"), let digits = digits(String(value.dropFirst())),
              let region = all.filter({ digits.count > $0.code.count && digits.hasPrefix($0.code) })
                .max(by: { rank($0, preferred: preferred) < rank($1, preferred: preferred) }) else { return nil }
        return (region, String(digits.dropFirst(region.code.count)))
    }

    private static func rank(_ region: PhoneRegion, preferred: PhoneRegion) -> Int {
        region.code.count * 3 + (region == preferred ? 2 : (region.id == "US" || region.id == "GB" || region.id == "RU" ? 1 : 0))
    }

    func identifier(for input: String) -> String? {
        let value = input.trimmingCharacters(in: .whitespacesAndNewlines)
        if value.hasPrefix("+") {
            guard let parsed = Self.parts(value, preferred: self) else { return nil }
            return parsed.region.canonical(parsed.number)
        }
        guard let digits = Self.digits(value), !digits.isEmpty else { return nil }
        let national = stripsTrunkPrefix && digits.hasPrefix("0") ? String(digits.dropFirst()) : digits
        return canonical(national)
    }

    private func canonical(_ digits: String) -> String? {
        guard !digits.isEmpty else { return nil }
        if self == .china {
            return digits.range(of: "^1[3-9][0-9]{9}$", options: .regularExpression) == nil ? nil : digits
        }
        let international = code + digits
        return (8...15).contains(international.count) ? "+" + international : nil
    }

    private static func digits(_ value: String) -> String? {
        guard value.allSatisfy({ ($0.isASCII && $0.isNumber) || " -()".contains($0) }) else { return nil }
        return value.filter { $0.isASCII && $0.isNumber }
    }
}

struct PhoneNumberField: View {
    @EnvironmentObject private var p: Preferences
    @Binding var region: PhoneRegion
    @Binding var number: String
    let placeholder: String
    let identifier: String
    var focusChanged: ((Bool) -> Void)? = nil
    @State private var showRegions = false
    @FocusState private var numberFocused: Bool

    var body: some View {
        HStack(spacing: 8) {
            Button {
                numberFocused = false
                showRegions = true
            } label: {
                HStack(spacing: 5) {
                    Text(region.prefix).monospacedDigit()
                        .font(.system(size: 15, weight: .medium))
                    Image(systemName: "chevron.down")
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(SkiffTheme.muted)
                }
                .foregroundStyle(SkiffTheme.ink)
                .padding(.horizontal, 12)
                .frame(minHeight: 44)
                .linearPanel(SkiffTheme.input, radius: SkiffTheme.radiusMD)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .fixedSize()
            .accessibilityLabel(p.text("国家或地区区号", "Country or region code"))
            .accessibilityValue(region.name(in: p.locale) + " " + region.prefix)
            .accessibilityIdentifier(identifier + "-region")

            SkiffInputFrame(focused: numberFocused) {
                TextField(placeholder, text: $number, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                    .foregroundStyle(SkiffTheme.ink)
                    .font(.system(size: 15))
                    .monospacedDigit()
                    .textFieldStyle(.plain)
                    .keyboardType(UIDevice.current.userInterfaceIdiom == .pad ? .numbersAndPunctuation : .phonePad)
                    .textContentType(.telephoneNumber)
                    .focused($numberFocused)
                    .submitLabel(.done)
                    .onSubmit { numberFocused = false }
                    .accessibilityIdentifier(identifier)
            }
        }
        .onChange(of: number) { previous, value in
            if value.count - previous.count > 1, let parsed = PhoneRegion.parts(value, preferred: region) {
                region = parsed.region
                // Preserve explicit international digits if splitting would remove a trunk prefix.
                guard !parsed.region.stripsTrunkPrefix || !parsed.number.hasPrefix("0") else { return }
                number = parsed.number
            }
        }
        .onChange(of: numberFocused) { _, focused in focusChanged?(focused) }
        .sheet(isPresented: $showRegions) {
            PhoneRegionPicker(selection: $region)
                .presentationDragIndicator(.visible)
                .presentationBackground(SkiffTheme.floatingBg)
        }
    }
}

private struct PhoneRegionPicker: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Binding var selection: PhoneRegion
    @State private var search = ""

    var body: some View {
        let locale = p.locale
        let query = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let regions = PhoneRegion.all
            .map { RegionRow(region: $0, name: $0.name(in: locale)) }
            .filter { item in
                query.isEmpty || item.name.localizedCaseInsensitiveContains(query)
                    || item.region.id.caseInsensitiveCompare(query) == .orderedSame
                    || item.region.prefix.hasPrefix(query) || item.region.code.hasPrefix(query)
            }
            .sorted {
                if $0.region == selection { return $1.region != selection }
                if $1.region == selection { return false }
                return $0.name.compare($1.name, locale: locale) == .orderedAscending
            }

        VStack(spacing: 0) {
            SkiffInputFrame {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityHidden(true)
                    let prompt = p.text("搜索国家、地区或区号", "Search countries, regions or codes")
                    TextField(prompt, text: $search, prompt: Text(prompt).foregroundStyle(SkiffTheme.muted))
                        .font(.system(size: 15))
                        .foregroundStyle(SkiffTheme.ink)
                        .textFieldStyle(.plain)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("skiff-phone-region-search")
                }
            }
            .padding(16)

            if regions.isEmpty {
                Text(p.text("未找到匹配的国家或地区", "No matching countries or regions"))
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(regions, id: \.region.id) { item in
                            Button {
                                selection = item.region
                                dismiss()
                            } label: {
                                HStack(spacing: 12) {
                                    Text(item.name)
                                        .foregroundStyle(SkiffTheme.ink)
                                    Spacer(minLength: 8)
                                    Text(item.region.prefix)
                                        .monospacedDigit()
                                        .foregroundStyle(SkiffTheme.muted)
                                    if item.region == selection {
                                        Image(systemName: "checkmark")
                                            .font(.system(size: 12, weight: .semibold))
                                            .foregroundStyle(SkiffTheme.accentText)
                                    }
                                }
                                .font(.system(size: 14))
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-phone-region-" + item.region.id)
                            .accessibilityAddTraits(item.region == selection ? .isSelected : [])
                            SkiffHairlineDivider()
                        }
                    }
                    .padding(.horizontal, 20)
                }
                .scrollDismissesKeyboard(.interactively)
            }
        }
        .navigationTitle(p.text("选择国家或地区", "Country or region"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button(p.text("关闭", "Close"), systemImage: "xmark") { dismiss() }
                    .accessibilityIdentifier("skiff-phone-region-close")
            }
        }
        .background(SkiffTheme.floatingBg.ignoresSafeArea())
        .skiffSheetNavigation()
    }

    private struct RegionRow {
        let region: PhoneRegion
        let name: String
    }
}
