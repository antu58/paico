import SwiftUI

struct SeatLoginView: View {
    let subscription: SeatSubscription?
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @State private var choosing = false
    @State private var selected: Seat.Device?

    var body: some View {
        Group {
            if state.admission.phase == .cancelFailed {
                VStack(spacing: 18) {
                    Text(p.text("未能取消登录", "Could not cancel sign-in"))
                    Button(p.text("重试", "Retry")) { state.cancelSeatLogin() }
                }
            } else if state.admission.phase == .cancelling {
                ProgressView(p.text("正在取消登录", "Cancelling sign-in"))
            } else if let seat = state.admission.snapshot, let waiting = seat.waiting {
                VStack {
                    ScrollView {
                        VStack(spacing: 18) {
                            Image(systemName: "clock").font(.system(size: 48)).foregroundStyle(LinearStyle.accentText)
                            Text(p.text("正在等待登录", "Waiting to sign in")).font(.title2.bold())
                            Text(p.text("\(waiting.name) 正在执行任务。名额释放后，这台设备将自动登录。",
                                        "\(waiting.name) is running a task. This device will sign in automatically when it finishes."))
                                .foregroundStyle(LinearStyle.muted)
                        }.padding(24)
                    }.defaultScrollAnchor(.center)
                    cancelButton
                }.frame(maxWidth: 460)
            } else if let seat = state.admission.snapshot, seat.complete, let limit = seat.limit {
                NavigationStack {
                    Group {
                        if limit == 20 { choices(seat) }
                        else { home(limit) }
                    }
                    .navigationDestination(isPresented: $choosing) { choices(seat) }
                }
            } else {
                VStack(spacing: 18) {
                    if state.busy { ProgressView() }
                    else {
                        ProgressView()
                            .recoveringRead(id: state.admission.epoch) {
                                if state.admission.phase == .checking { await state.refresh(automatic: true) }
                                else { await state.refreshSeat(epoch: state.admission.epoch) }
                                return state.admission.snapshot?.complete == true
                            }
                        if state.admission.snapshot?.attempt != nil { cancelButton }
                        else { Button(p.text("退出登录", "Sign out")) { Task { await state.signOut() } } }
                    }
                }
            }
        }
        .multilineTextAlignment(.center)
        .foregroundStyle(LinearStyle.ink)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(LinearStyle.canvas.ignoresSafeArea())
        .fullScreenCover(item: $state.subscription) { $0.view }
    }

    private var cancelButton: some View {
        Button {
            state.cancelSeatLogin()
        } label: {
            Text(p.text("取消登录", "Cancel sign-in"))
                .foregroundStyle(LinearStyle.muted)
                .frame(maxWidth: .infinity, minHeight: 48).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 20).padding(.bottom, 8)
        .accessibilityIdentifier("seat-cancel")
    }

    private func home(_ limit: Int) -> some View {
        GeometryReader { geo in
            let wide = geo.size.width >= 720 && geo.size.height >= 420
            let width = min(geo.size.width * (wide ? 0.45 : 0.9), geo.size.height * (wide ? 1 : 0.46), 420)
            let layout = wide ? AnyLayout(HStackLayout(spacing: 24)) : AnyLayout(VStackLayout(spacing: 0))
            layout {
                if wide { SeatIllustration().frame(width: width) }
                VStack(spacing: 0) {
                    ScrollView {
                        VStack(spacing: 16) {
                            if !wide { SeatIllustration().frame(width: width) }
                            Text(p.text("同时登录的设备已达上限", "Device limit reached"))
                                .font(.title2.bold())
                            Text(p.text("当前套餐支持 \(limit) 台设备同时在线。",
                                        "Your plan supports \(limit) devices at the same time."))
                                .foregroundStyle(LinearStyle.muted)
                            if subscription != nil {
                                Text(limit == 2 ? p.text("升级后可选 4 台或 20 台。", "Upgrade to use 4 or 20 devices.")
                                                : p.text("升级后可同时在线 20 台。", "Upgrade to use 20 devices."))
                                    .foregroundStyle(LinearStyle.muted)
                            }
                        }.padding(.vertical, 20).frame(maxWidth: .infinity)
                    }
                    .defaultScrollAnchor(.center)
                    .scrollBounceBehavior(.basedOnSize)
                    VStack(spacing: 10) {
                        if let build = subscription {
                            action(p.text("升级套餐", "Upgrade plan"), primary: true) { state.openSubscription(build) }
                        }
                        action(p.text("退出一台设备以继续", "Sign out a device to continue"), primary: subscription == nil) {
                            choosing = true
                        }
                    }.padding(.horizontal, 20)
                    cancelButton
                }.frame(maxWidth: 440, maxHeight: wide ? 430 : .infinity)
            }.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(LinearStyle.canvas)
    }

    private func action(_ title: String, primary: Bool, run: @escaping () -> Void) -> some View {
        Button(action: run) {
            Text(title).font(.headline)
                .padding(.horizontal, 8).padding(.vertical, 10)
                .frame(maxWidth: .infinity, minHeight: 50)
                .foregroundStyle(primary ? LinearStyle.onAccent : LinearStyle.ink)
                .background(primary ? LinearStyle.composerSendBg : LinearStyle.surface, in: RoundedRectangle(cornerRadius: 14))
                .contentShape(Rectangle())
        }.buttonStyle(.plain)
    }

    private func choices(_ seat: Seat) -> some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 22) {
                    ForEach([true, false], id: \.self) { recommended in
                        let rows = (seat.devices ?? []).filter { $0.recommended == recommended }
                        if !rows.isEmpty {
                            VStack(alignment: .leading, spacing: 10) {
                                Text(recommended ? p.text("推荐退出", "Recommended") : p.text("其他设备", "Other devices"))
                                    .font(.subheadline.weight(.medium)).foregroundStyle(LinearStyle.muted)
                                VStack(spacing: 0) {
                                    ForEach(Array(rows.enumerated()), id: \.element.id) { index, device in
                                        if index > 0 { Divider().padding(.leading, 56) }
                                        deviceRow(device, index: index)
                                    }
                                }.background(LinearStyle.card, in: RoundedRectangle(cornerRadius: 16))
                            }
                        }
                    }
                }.padding(20)
            }
            if state.seatSubmitting { ProgressView() }
            cancelButton
        }
        .frame(maxWidth: 560)
        .frame(maxWidth: .infinity)
        .background(LinearStyle.canvas)
        .navigationTitle(p.text("选择要退出的设备", "Choose a device to sign out"))
        .navigationBarTitleDisplayMode(.inline)
        .alert(p.text("确认退出设备", "Sign out device?"),
               isPresented: Binding(get: { selected != nil }, set: { if !$0 { selected = nil } }), presenting: selected) { device in
            Button(p.text("取消", "Cancel"), role: .cancel) {}
            Button(p.text("确认退出", "Sign out"), role: .destructive) {
                guard state.admission.snapshot?.devices?.first(where: { $0.id == device.id }) == device else { return }
                Task { await state.swapSeat(device.id) }
            }
        } message: { device in
            Text(device.name + "\n" + (device.busy ?
                p.text("该设备有正在执行的任务，将在当前任务完成后自动下线。当前任务不会中断。",
                       "This device will sign out automatically after its current task finishes. The task will not be interrupted.") :
                p.text("确认后，所选设备将退出登录，这台设备将使用空出的名额登录。",
                       "The selected device will sign out so you can sign in here.")))
        }
    }

    private func deviceRow(_ device: Seat.Device, index: Int) -> some View {
        let kind: (String, String) = switch device.kind {
        case "phone": (p.text("手机", "Phone"), "iphone")
        case "tablet": (p.text("平板", "Tablet"), "ipad")
        case "web": ("Web", "globe")
        default: (p.text("电脑", "Computer"), "desktopcomputer")
        }
        return Button {
            selected = device
        } label: {
            HStack(spacing: 12) {
                Group {
                    if device.recommended { Text(String(index + 1)).font(.headline) }
                    else { Image(systemName: kind.1) }
                }
                .foregroundStyle(device.recommended ? LinearStyle.accentText : LinearStyle.inkMuted)
                .frame(width: 32, height: 32).background(LinearStyle.surface, in: Circle())
                VStack(alignment: .leading, spacing: 5) {
                    Text(device.name).font(.headline).lineLimit(1)
                    Text(kind.0 + " · " + detail(device)).font(.footnote)
                        .foregroundStyle(device.busy ? LinearStyle.amber : LinearStyle.muted)
                }.multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.caption).foregroundStyle(LinearStyle.weak)
            }
            .padding(14).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(state.seatSubmitting || device.seat_state != "active")
    }

    private func detail(_ device: Seat.Device) -> String {
        if device.busy { return p.text("正在执行任务", "Running a task") }
        let status = device.connected ? p.text("在线空闲", "Online, idle") : p.text("离线，仍占名额", "Offline, still signed in")
        guard let raw = device.last_used_at,
              let date = (try? Date(raw, strategy: .iso8601)) ?? (try? Date(raw, strategy: .iso8601.time(includingFractionalSeconds: true))),
              let days = Calendar.current.dateComponents([.day], from: date, to: Date()).day, days > 0 else { return status }
        return status + " · " + p.text("\(days) 天未使用", days == 1 ? "Last used yesterday" : "Last used \(days) days ago")
    }
}

struct SeatIllustration: View {
    static let mascot = Bundle.main.path(forResource: "first-pai", ofType: "png").flatMap(UIImage.init(contentsOfFile:))

    var body: some View {
        GeometryReader { geo in
            let w = geo.size.width
            ZStack {
                Ellipse().fill(RadialGradient(colors: [LinearStyle.accent.opacity(0.23), .clear], center: .center, startRadius: 0, endRadius: w * 0.43))
                ForEach([-20.0, 24.0], id: \.self) { angle in
                    Ellipse().stroke(LinearStyle.accentText.opacity(0.3), style: StrokeStyle(lineWidth: 1, dash: angle < 0 ? [] : [3, 5]))
                        .frame(width: w * 0.81, height: w * 0.45).rotationEffect(.degrees(angle))
                }
                if let mascot = Self.mascot {
                    Image(uiImage: mascot).resizable().scaledToFit().frame(width: w * 0.46)
                        .shadow(color: LinearStyle.accent.opacity(0.25), radius: 12, y: 8)
                }
                ForEach(Array(["iphone", "desktopcomputer", "laptopcomputer", "ipad"].enumerated()), id: \.offset) { index, name in
                    Image(systemName: name).font(.system(size: w * 0.14, weight: .medium))
                        .foregroundStyle(LinearStyle.accentText.gradient)
                        .rotationEffect(.degrees(index % 2 == 0 ? -10 : 10))
                        .offset(x: w * (index % 2 == 0 ? -0.31 : 0.31), y: w * (index < 2 ? -0.18 : 0.18))
                }
                Image(systemName: "sparkle").foregroundStyle(LinearStyle.statusRunning).offset(x: w * 0.12, y: -w * 0.25)
            }
        }.aspectRatio(1.24, contentMode: .fit).accessibilityHidden(true)
    }
}
