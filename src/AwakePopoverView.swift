import AppKit
import SwiftUI

struct AwakePopoverView: View {
    @ObservedObject var model: AwakePopoverModel
    let onOpenSettings: () -> Void
    let onAddApp: () -> Void
    let onDismiss: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private let presetDurations: [(title: String, label: String, seconds: Int)] = [
        ("∞", "Indefinite", 0),
        ("30m", "30 minutes", 1_800),
        ("1h", "1 hour", 3_600),
        ("2h", "2 hours", 7_200),
        ("4h", "4 hours", 14_400),
        ("8h", "8 hours", 28_800)
    ]

    private var currentDurationLabel: String {
        if let found = presetDurations.first(where: { $0.seconds == model.currentDuration }) {
            return found.label
        }
        let secs = model.currentDuration
        guard secs > 0 else { return "Indefinite" }
        if secs >= 3600 {
            return "\(secs / 3600) hr\(secs >= 7200 ? "s" : "")"
        }
        return "\(secs / 60) min"
    }

    private var motion: Animation? {
        reduceMotion ? nil : .easeInOut(duration: 0.18)
    }

    private var isManualOn: Bool {
        model.status?.isManualActive == true
    }

    private var isActive: Bool {
        model.status?.active == true
    }

    private var isBatterySuppressed: Bool {
        model.status?.batterySuppressed == true
    }

    private var isThermalSuppressed: Bool {
        model.status?.isThermalSuppressed == true || model.isThermalThrottled
    }

    var body: some View {
        ZStack {
            VStack(alignment: .leading, spacing: 12) {
                statusHeader

                if model.status?.recoveryPending == true {
                    recoveryBanner
                }

                if let error = model.errorMessage {
                    errorBanner(error)
                }

                mainActionButton

                durationSection

                if !activeCommandLeases.isEmpty {
                    Divider()
                        .padding(.vertical, 2)

                    activeHoldsSection
                }

                Divider()
                    .padding(.vertical, 2)

                automationsSection

                Divider()
                    .padding(.vertical, 2)

                batteryGuardRow

                Divider()
                    .padding(.vertical, 2)

                lidSupportRow

                Divider()
                    .padding(.vertical, 2)

                displayAwakeRow

                Divider()
                    .padding(.vertical, 2)

                footerRow
            }
            .padding(14)
            .disabled(model.showingLidPrompt)

            if model.showingLidPrompt {
                Color.black.opacity(0.28)
                    .ignoresSafeArea()
                    .onTapGesture {
                        model.cancelLidPrompt()
                    }

                LidPromptModalView(
                    model: model,
                    isSheet: false,
                    onConfirm: { withLid, dontAskAgain in
                        model.confirmTurnOn(withLidSupport: withLid, dontAskAgain: dontAskAgain)
                    },
                    onCancel: {
                        model.cancelLidPrompt()
                    }
                )
                .padding(14)
                .transition(.opacity.combined(with: .scale(scale: 0.96)))
            }
        }
        .animation(motion, value: model.showingLidPrompt)
        .frame(width: 340, alignment: .top)
        .onExitCommand {
            if model.showingLidPrompt {
                model.cancelLidPrompt()
            } else {
                onDismiss()
            }
        }
    }

    // MARK: - Header
    private var statusHeader: some View {
        HStack(spacing: 12) {
            ZStack {
                Circle()
                    .fill(statusBadgeBackground)
                    .frame(width: 38, height: 38)

                Image(systemName: statusIconName)
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundColor(statusIconColor)
            }

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(statusTitle)
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundColor(.primary)

                    assertionStatusIndicator
                }

                Text(statusDetail)
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }

            Spacer(minLength: 4)

            Button(action: onOpenSettings) {
                Image(systemName: "gearshape")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundColor(.secondary)
                    .padding(6)
                    .background(Color.primary.opacity(0.04), in: Circle())
            }
            .buttonStyle(.plain)
            .help("Open Settings (⌘,)")
        }
    }

    private var statusTitle: String {
        if isThermalSuppressed { return "Paused by Heat" }
        guard let status = model.status else { return "Awake" }
        if status.batterySuppressed { return "Paused by Battery" }
        if status.clamshellTimedOut == true { return "Paused (Backpack)" }
        if status.active { return "Awake Active" }
        return "Awake Inactive"
    }

    private var statusDetail: String {
        if isThermalSuppressed {
            return "Thermal Guard • High Mac temperature"
        }
        guard let status = model.status else { return "Checking sleep assertions…" }
        if status.batterySuppressed {
            return "Battery Guard • Below \(status.effectiveBatteryGuardThreshold)% on battery"
        }
        if status.clamshellTimedOut == true {
            return "Backpack Clamshell • \(status.formattedClamshellTimeout) battery limit reached"
        }
        if let timeFormatted = model.timeRemainingFormatted, isManualOn {
            return "Manual timer active • \(timeFormatted) remaining"
        }
        return status.activeReasonSummary
    }

    private var statusBadgeBackground: Color {
        if isThermalSuppressed || isBatterySuppressed || model.status?.clamshellTimedOut == true {
            return Color.orange.opacity(0.18)
        } else if isActive {
            return Color.green.opacity(0.18)
        } else {
            return Color.secondary.opacity(0.12)
        }
    }

    private var statusIconName: String {
        if isThermalSuppressed {
            return "thermometer.sun.fill"
        } else if isBatterySuppressed {
            return "pause.fill"
        } else if model.status?.clamshellTimedOut == true {
            return "briefcase.fill"
        } else if isActive {
            return "eye.fill"
        } else {
            return "moon.zzz.fill"
        }
    }

    private var statusIconColor: Color {
        if isThermalSuppressed || isBatterySuppressed || model.status?.clamshellTimedOut == true {
            return .orange
        } else if isActive {
            return .green
        } else {
            return .secondary
        }
    }

    private var assertionStatusIndicator: some View {
        let isPaused = isThermalSuppressed || isBatterySuppressed || model.status?.clamshellTimedOut == true
        let dotColor: Color = isPaused ? .orange : (isActive ? .green : .secondary.opacity(0.4))
        let textColor: Color = isPaused ? .orange : (isActive ? .green : .secondary)
        let labelText: String = isPaused ? "Paused" : (isActive ? "Asserted" : "Idle")

        return HStack(spacing: 4) {
            Circle()
                .fill(dotColor)
                .frame(width: 6, height: 6)
            Text(labelText)
                .font(.system(size: 9, weight: .semibold))
                .foregroundColor(textColor)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(Color.primary.opacity(0.04), in: Capsule())
    }

    // MARK: - Recovery Banner
    private var recoveryBanner: some View {
        HStack(alignment: .center, spacing: 8) {
            Image(systemName: "arrow.counterclockwise.circle.fill")
                .font(.caption)
                .foregroundColor(.orange)

            Text(model.status?.recoveryWarning?.isEmpty == false
                 ? model.status!.recoveryWarning!
                 : "A previous system sleep setting needs recovery.")
                .font(.caption)
                .foregroundColor(.primary)
                .lineLimit(2)

            Spacer(minLength: 4)

            Button("Restore") {
                model.recover()
            }
            .buttonStyle(.bordered)
            .controlSize(.mini)
            .disabled(model.isBusy)
        }
        .padding(8)
        .background(Color.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 8))
    }

    // MARK: - Error Banner
    private func errorBanner(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.caption)
                .foregroundColor(.orange)
                .padding(.top, 1)

            Text(message)
                .font(.caption)
                .foregroundColor(.primary)
                .lineLimit(3)

            Spacer()

            Button(action: { model.clearError() }) {
                Image(systemName: "xmark")
                    .font(.caption2.weight(.bold))
                    .foregroundColor(.secondary)
            }
            .buttonStyle(.plain)
        }
        .padding(8)
        .background(Color.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 8))
    }

    // MARK: - Main Action Button
    private var mainActionButton: some View {
        Button {
            model.toggleAwake()
        } label: {
            HStack(spacing: 8) {
                if model.isBusy {
                    ProgressView()
                        .controlSize(.small)
                } else {
                    Image(systemName: isManualOn ? "moon.zzz.fill" : "eye.fill")
                        .font(.body.weight(.semibold))
                }

                Text(model.isBusy ? "Updating…" : (isManualOn ? "Turn Off Awake" : "Turn On Awake"))
                    .font(.body.weight(.semibold))

                Spacer()

                Text("⌘T")
                    .font(.caption.weight(.medium))
                    .opacity(isManualOn ? 0.6 : 0.8)
            }
        }
        .buttonStyle(MainActionButtonStyle(isManualOn: isManualOn))
        .keyboardShortcut("t", modifiers: .command)
        .disabled(model.isBusy)
        .accessibilityHint(isManualOn ? "Turns off sleep prevention" : "Prevents this Mac from sleeping")
    }

    private struct MainActionButtonStyle: ButtonStyle {
        let isManualOn: Bool
        @Environment(\.colorScheme) private var colorScheme

        func makeBody(configuration: Configuration) -> some View {
            configuration.label
                .foregroundColor(foregroundColor)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                .frame(maxWidth: .infinity)
                .background(
                    backgroundColor(isPressed: configuration.isPressed),
                    in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .stroke(borderColor, lineWidth: 1)
                )
                .opacity(configuration.isPressed ? 0.85 : 1.0)
        }

        private var foregroundColor: Color {
            if !isManualOn {
                return .white
            }
            return colorScheme == .dark ? .black : .primary
        }

        private func backgroundColor(isPressed: Bool) -> Color {
            if !isManualOn {
                return isPressed ? Color.accentColor.opacity(0.8) : Color.accentColor
            }
            if colorScheme == .dark {
                return isPressed ? Color(white: 0.85) : Color.white
            } else {
                return isPressed ? Color(white: 0.94) : Color.white
            }
        }

        private var borderColor: Color {
            if !isManualOn {
                return .clear
            }
            return colorScheme == .dark ? .clear : Color.primary.opacity(0.15)
        }
    }

    // MARK: - Duration Selector
    private var durationSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Label("Duration", systemImage: "clock")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)

                Spacer()

                if let timeFormatted = model.timeRemainingFormatted, isManualOn {
                    HStack(spacing: 4) {
                        Image(systemName: "timer")
                            .font(.system(size: 10))
                        Text(timeFormatted)
                            .font(.caption.weight(.medium))
                    }
                    .foregroundColor(.accentColor)
                } else {
                    Text(currentDurationLabel)
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
            }

            HStack(spacing: 4) {
                ForEach(presetDurations, id: \.seconds) { item in
                    let isSelected = model.currentDuration == item.seconds
                    Button {
                        model.selectDuration(item.seconds)
                    } label: {
                        Text(item.title)
                            .font(.system(size: 11, weight: isSelected ? .semibold : .regular))
                            .foregroundColor(isSelected ? .white : .primary)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 4)
                            .frame(maxWidth: .infinity)
                            .background(
                                isSelected ? Color.accentColor : Color.primary.opacity(0.04),
                                in: RoundedRectangle(cornerRadius: 6)
                            )
                    }
                    .buttonStyle(.plain)
                    .disabled(model.isBusy)
                    .help(item.label)
                    .accessibilityLabel(item.label)
                }
            }
        }
    }

    private var activeCommandLeases: [AwakeStatus.Lease] {
        (model.status?.requests ?? []).filter { $0.source == "command" }
    }

    // MARK: - Active Holds & Commands
    private var activeHoldsSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Label("Active Holds & Commands", systemImage: "terminal.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                Spacer()
                Text("\(activeCommandLeases.count)")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(.accentColor)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(Color.accentColor.opacity(0.12), in: Capsule())
            }

            VStack(spacing: 5) {
                ForEach(activeCommandLeases, id: \.id) { lease in
                    HStack(spacing: 8) {
                        Image(systemName: lease.id.hasPrefix("hold:") ? "pin.fill" : "bolt.fill")
                            .font(.system(size: 11))
                            .foregroundColor(.accentColor)
                            .frame(width: 14)

                        VStack(alignment: .leading, spacing: 1) {
                            Text(lease.reason.isEmpty ? lease.id : lease.reason)
                                .font(.system(size: 11, weight: .medium))
                                .lineLimit(1)
                            if let expires = lease.expiresAt {
                                let rem = max(0, Int(expires.timeIntervalSinceNow))
                                Text("Expires in \(AwakeStatus.formatTimeoutMinutes(max(1, (rem + 59) / 60)))")
                                    .font(.system(size: 9))
                                    .foregroundColor(.secondary)
                            }
                        }

                        Spacer(minLength: 4)

                        if lease.id.hasPrefix("hold:") {
                            Button("Release") {
                                model.releaseLease(lease.id)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.mini)
                            .disabled(model.isBusy)
                        }
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 5)
                    .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 6))
                }
            }
        }
    }

    // MARK: - Automations
    private var automationsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label("Automations", systemImage: "sparkles")
                    .font(.subheadline.weight(.semibold))

                if let count = model.status?.rules.count, count > 0 {
                    let activeCount = model.status?.rules.filter(\.enabled).count ?? 0
                    Text("\(activeCount)/\(count)")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundColor(.secondary)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Color.primary.opacity(0.05), in: Capsule())
                }

                Spacer()

                if let count = model.status?.rules.count, count > 0 {
                    let snoozed = model.status?.isSnoozed == true
                    Button {
                        model.toggleSnooze()
                    } label: {
                        HStack(spacing: 3) {
                            Image(systemName: snoozed ? "play.fill" : "moon.zzz")
                                .font(.system(size: 9))
                            Text(snoozed ? "Resume" : "Snooze 30m")
                                .font(.system(size: 10, weight: .medium))
                        }
                        .foregroundColor(snoozed ? .orange : .secondary)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 3)
                        .background(
                            (snoozed ? Color.orange.opacity(0.14) : Color.primary.opacity(0.04)),
                            in: Capsule()
                        )
                    }
                    .buttonStyle(.plain)
                    .disabled(model.isBusy)
                    .help(snoozed ? "Resume automation rules now" : "Pause automation rules for 30 minutes")
                }

                Menu {
                    Button("Add Application Rule…", action: onAddApp)
                    Divider()
                    Button("Manage rules in Settings…", action: onOpenSettings)
                } label: {
                    Image(systemName: "plus")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(.secondary)
                        .padding(4)
                        .background(Color.primary.opacity(0.04), in: Circle())
                }
                .menuStyle(.borderlessButton)
                .help("Add an automation rule")
            }

            if let rules = model.status?.rules, !rules.isEmpty {
                VStack(spacing: 6) {
                    ForEach(rules, id: \.id) { rule in
                        automationRow(rule)
                    }
                }
                .padding(.vertical, 2)
            } else {
                HStack(spacing: 8) {
                    Image(systemName: "bolt.slash")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    Text("No automation rules configured yet.")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    Spacer()
                }
                .padding(.vertical, 4)
            }
        }
    }

    private func automationRow(_ rule: AwakeStatus.Rule) -> some View {
        let isAct = isRuleActive(rule)
        let appOpen = isAppOpen(for: rule)
        let statusCol = ruleStatusColor(rule, isActive: isAct, isAppOpen: appOpen)

        return HStack(spacing: 8) {
            Image(systemName: ruleIcon(rule.kind))
                .font(.system(size: 13))
                .foregroundColor(isAct ? Color(red: 0.2, green: 0.78, blue: 0.35) : (rule.enabled ? .accentColor : .secondary))
                .frame(width: 18)

            VStack(alignment: .leading, spacing: 3) {
                Text(rule.name)
                    .font(.system(size: 12, weight: .medium))
                    .lineLimit(1)
                    .layoutPriority(1)
                HStack(spacing: 6) {
                    Text(ruleKindDescription(rule.kind))
                        .font(.system(size: 10))
                        .foregroundColor(.secondary)
                    Circle()
                        .fill(statusCol)
                        .frame(width: 6, height: 6)
                        .help(ruleStatusTooltip(rule, isActive: isAct, isAppOpen: appOpen))
                }
            }

            Spacer(minLength: 4)

            Button {
                model.performRuleAction(rule.enabled ? "disable" : "enable", ruleID: rule.id)
            } label: {
                Image(systemName: rule.enabled ? "pause.circle" : "play.circle")
                    .font(.system(size: 15))
                    .foregroundColor(rule.enabled ? .secondary : .accentColor)
            }
            .buttonStyle(.plain)
            .help(rule.enabled ? "Pause rule" : "Enable rule")

            Menu {
                Button(rule.enabled ? "Pause Rule" : "Enable Rule") {
                    model.performRuleAction(rule.enabled ? "disable" : "enable", ruleID: rule.id)
                }
                Divider()
                Button("Delete Rule", role: .destructive) {
                    model.performRuleAction("remove", ruleID: rule.id)
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundColor(.secondary)
                    .padding(3)
            }
            .menuStyle(.borderlessButton)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 7))
    }

    private func isRuleActive(_ rule: AwakeStatus.Rule) -> Bool {
        if rule.active == true { return true }
        return model.status?.requests.contains(where: { $0.id == "rule:\(rule.id)" }) == true
    }

    private func isAppOpen(for rule: AwakeStatus.Rule) -> Bool {
        SystemMonitor.isAppOpen(for: rule)
    }

    private func ruleStatusColor(_ rule: AwakeStatus.Rule, isActive: Bool, isAppOpen: Bool) -> Color {
        guard rule.enabled else { return .secondary.opacity(0.6) }
        if isActive {
            return Color(red: 0.2, green: 0.78, blue: 0.35)
        }
        if rule.kind == "work_process" && isAppOpen {
            return Color.orange
        }
        return .secondary.opacity(0.5)
    }

    private func ruleStatusTooltip(_ rule: AwakeStatus.Rule, isActive: Bool, isAppOpen: Bool) -> String {
        guard rule.enabled else { return "Rule paused" }
        switch rule.kind {
        case "work_process":
            if isActive {
                return "Agent / Task running (Active)"
            } else if isAppOpen {
                return "App open, idle"
            } else {
                return "App closed"
            }
        case "app_open":
            if isActive {
                return "App is open (Active)"
            } else {
                return "App closed"
            }
        default:
            return isActive ? "Active" : "Inactive"
        }
    }

    private func ruleIcon(_ kind: String) -> String {
        switch kind {
        case "app_open": return "app.badge.checkmark"
        default: return "cpu"
        }
    }

    private func ruleKindDescription(_ kind: String) -> String {
        switch kind {
        case "app_open": return "App is open"
        default: return "Working (CPU > 5%)"
        }
    }

    // MARK: - Battery Guard
    private var batteryGuardRow: some View {
        let threshold = model.status?.effectiveBatteryGuardThreshold ?? 20
        return HStack(spacing: 10) {
            Image(systemName: "battery.25percent")
                .font(.system(size: 14))
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 1) {
                Text("Battery Guard")
                    .font(.system(size: 12, weight: .medium))
                Text("Pause sleep prevention below \(threshold)% on battery")
                    .font(.system(size: 10))
                    .foregroundColor(.secondary)
            }

            Spacer()

            Toggle("", isOn: Binding(
                get: { model.status?.batteryGuardEnabled == true },
                set: { _ in model.toggleBatteryGuard() }
            ))
            .toggleStyle(.switch)
            .labelsHidden()
            .controlSize(.small)
            .disabled(model.isBusy)
        }
    }

    // MARK: - Lid-Closed Support Row
    private var lidSupportRow: some View {
        let isPersistentOn = model.status?.lidSupportEnabled == true
        let isSessionOn = model.status?.isLidSessionActive == true
        let isLidOn = isPersistentOn || isSessionOn

        return HStack(spacing: 10) {
            Image(systemName: "laptopcomputer")
                .font(.system(size: 14))
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 5) {
                    Text("Keep Running With Lid Closed")
                        .font(.system(size: 12, weight: .medium))
                    if isPersistentOn && isActive {
                        Text("Active")
                            .font(.system(size: 9, weight: .bold))
                            .foregroundColor(.green)
                            .padding(.horizontal, 4)
                            .padding(.vertical, 1)
                            .background(Color.green.opacity(0.12), in: Capsule())
                    } else if isSessionOn && isActive {
                        Text("This Session")
                            .font(.system(size: 9, weight: .bold))
                            .foregroundColor(.accentColor)
                            .padding(.horizontal, 4)
                            .padding(.vertical, 1)
                            .background(Color.accentColor.opacity(0.12), in: Capsule())
                    }
                }
                Text("Continue tasks even when your MacBook lid is closed")
                    .font(.system(size: 10))
                    .foregroundColor(.secondary)
            }

            Spacer()

            if model.sudoersConfigured || isSessionOn {
                Toggle("", isOn: Binding(
                    get: { isLidOn },
                    set: { model.setLidSupport($0) }
                ))
                .toggleStyle(.switch)
                .labelsHidden()
                .controlSize(.small)
                .disabled(model.isBusy)
            } else {
                Button("Setup…") {
                    model.requestSudoersPermission()
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
                .help("Grant one-time permission to allow tasks to continue when folding your MacBook screen")
            }
        }
    }

    // MARK: - Keep Display Awake Row
    private var displayAwakeRow: some View {
        HStack(spacing: 10) {
            Image(systemName: "sun.max")
                .font(.system(size: 14))
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 1) {
                Text("Keep Display Awake")
                    .font(.system(size: 12, weight: .medium))
                Text("Prevent screen from dimming or turning off while active")
                    .font(.system(size: 10))
                    .foregroundColor(.secondary)
            }

            Spacer()

            Toggle("", isOn: Binding(
                get: { model.status?.displayAwakeEnabled == true },
                set: { model.setDisplayAwake($0) }
            ))
            .toggleStyle(.switch)
            .labelsHidden()
            .controlSize(.small)
            .disabled(model.isBusy)
        }
    }

    // MARK: - Footer
    private var footerRow: some View {
        HStack {
            Button(action: onOpenSettings) {
                Label("Settings…", systemImage: "gearshape")
                    .font(.system(size: 12))
            }
            .buttonStyle(.plain)
            .keyboardShortcut(",", modifiers: .command)

            Spacer()

            Button(action: { NSApplication.shared.terminate(nil) }) {
                Label("Quit Awake", systemImage: "power")
                    .font(.system(size: 12))
            }
            .buttonStyle(.plain)
            .keyboardShortcut("q", modifiers: .command)
        }
        .foregroundColor(.secondary)
    }
}
