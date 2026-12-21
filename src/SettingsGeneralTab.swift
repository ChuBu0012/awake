import AppKit
import SwiftUI

// MARK: - General Tab View
extension AwakeSettingsView {
    var generalTabView: some View {
        VStack(alignment: .leading, spacing: 18) {
            // Section 1: System Status
            VStack(alignment: .leading, spacing: 8) {
                Text("System Status")
                    .font(.headline)

                HStack(spacing: 12) {
                    Image(systemName: model.status?.active == true ? "eye.fill" : "moon.zzz")
                        .font(.title2)
                        .foregroundColor(model.status?.active == true ? .green : .secondary)

                    VStack(alignment: .leading, spacing: 2) {
                        Text(model.status?.active == true ? "Awake is Active" : "Awake is Inactive")
                            .font(.body.weight(.medium))
                        Text(model.status?.activeReasonSummary ?? "Normal macOS sleep behavior active")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()

                    Button(model.status?.active == true ? "Turn Off" : "Turn On") {
                        model.toggleAwake()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))
            }

            // Section 2: Battery & Power
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Text("Power & Startup")
                        .font(.headline)
                    Spacer()
                    Button {
                        settingsState.checkSystemStatus()
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "arrow.clockwise")
                            Text("Re-check")
                        }
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                    .help("Re-check LaunchAgent and sudoers status")
                }

                let batteryThreshold = model.status?.effectiveBatteryGuardThreshold ?? 20
                let batteryThresholdOptions = [10, 15, 20, 25, 30, 40, 50]

                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Battery Guard")
                                .font(.body.weight(.medium))
                            Text("Pause sleep prevention below \(batteryThreshold)% when running on battery power")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                        Spacer()
                        Toggle("", isOn: Binding(
                            get: { model.status?.batteryGuardEnabled == true },
                            set: { _ in model.toggleBatteryGuard() }
                        ))
                        .toggleStyle(.switch)
                        .labelsHidden()
                        .disabled(model.isBusy)
                    }

                    if model.status?.batteryGuardEnabled == true {
                        Divider()
                        HStack {
                            Text("Pause threshold")
                                .font(.caption)
                                .foregroundColor(.secondary)
                            Spacer()
                            Picker("", selection: Binding(
                                get: { batteryThresholdOptions.contains(batteryThreshold) ? batteryThreshold : 20 },
                                set: { model.setBatteryGuardThreshold($0) }
                            )) {
                                ForEach(batteryThresholdOptions, id: \.self) { pct in
                                    Text("\(pct)%").tag(pct)
                                }
                            }
                            .labelsHidden()
                            .frame(width: 90)
                            .disabled(model.isBusy)
                        }
                    }
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text("Start Awake at Login")
                                .font(.body.weight(.medium))
                            if settingsState.startAtLogin {
                                Text(settingsState.isLaunchAgentLoaded ? "✓ Verified (LaunchAgent)" : "Enabled")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(settingsState.isLaunchAgentLoaded ? .green : .orange)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(settingsState.isLaunchAgentLoaded ? Color.green.opacity(0.12) : Color.orange.opacity(0.12), in: Capsule())
                            }
                        }
                        Text("Automatically launch Awake in the menu bar when your Mac boots")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Toggle("", isOn: Binding(
                        get: { settingsState.startAtLogin },
                        set: { settingsState.toggleStartAtLogin($0) }
                    ))
                        .toggleStyle(.switch)
                        .labelsHidden()
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                if let err = settingsState.loginItemError {
                    HStack(spacing: 8) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .foregroundColor(.orange)
                            .font(.caption)
                        Text(err)
                            .font(.caption)
                            .foregroundColor(.primary)
                        Spacer()
                        Button("Dismiss") {
                            settingsState.loginItemError = nil
                        }
                        .buttonStyle(.plain)
                        .font(.caption2.weight(.semibold))
                        .foregroundColor(.secondary)
                    }
                    .padding(8)
                    .background(Color.orange.opacity(0.1), in: RoundedRectangle(cornerRadius: 6))
                }
            }

            // Section 3: Hardware / Clamshell
            VStack(alignment: .leading, spacing: 8) {
                Text("Hardware & Permissions")
                    .font(.headline)

                let isPersistentLidOn = model.status?.lidSupportEnabled == true
                let isSessionLidOn = model.status?.isLidSessionActive == true
                let isLidOn = isPersistentLidOn || isSessionLidOn

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text("Keep Running With Lid Closed")
                                .font(.body.weight(.medium))
                            if !settingsState.sudoersConfigured && !isSessionLidOn {
                                Text("Setup Required")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(.secondary)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(Color.primary.opacity(0.06), in: Capsule())
                            } else if isPersistentLidOn {
                                Text(model.status?.active == true ? "✓ Active" : "✓ Enabled")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(.green)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(Color.green.opacity(0.12), in: Capsule())
                            } else if isSessionLidOn {
                                Text("✓ This Session")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(.accentColor)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(Color.accentColor.opacity(0.12), in: Capsule())
                            } else {
                                Text("Disabled")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(.secondary)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(Color.primary.opacity(0.06), in: Capsule())
                            }
                        }
                        Text("Allow background downloads, builds, and AI tasks to continue running when your MacBook lid is closed")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    if !settingsState.sudoersConfigured && !isSessionLidOn {
                        Button("Configure Once…", action: settingsState.configureSudoersOnce)
                            .buttonStyle(.borderedProminent)
                    } else {
                        Toggle("", isOn: Binding(
                            get: { isLidOn },
                            set: { model.setLidSupport($0) }
                        ))
                        .toggleStyle(.switch)
                        .labelsHidden()
                        .disabled(model.isBusy)
                    }
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                let clamshellMinutes = model.status?.effectiveClamshellTimeoutMinutes ?? 120
                let clamshellOptions: [(label: String, minutes: Int)] = [
                    ("30 minutes", 30),
                    ("1 hour", 60),
                    ("2 hours", 120),
                    ("4 hours", 240),
                    ("8 hours", 480),
                    ("Unlimited (Off)", 0)
                ]

                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Backpack Clamshell Limit (on Battery)")
                                .font(.body.weight(.medium))
                            Text("Maximum time to stay awake with lid closed on battery power")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                        Spacer()
                        Picker("", selection: Binding(
                            get: { clamshellOptions.contains(where: { $0.minutes == clamshellMinutes }) ? clamshellMinutes : 120 },
                            set: { model.setClamshellTimeoutMinutes($0) }
                        )) {
                            ForEach(clamshellOptions, id: \.minutes) { opt in
                                Text(opt.label).tag(opt.minutes)
                            }
                        }
                        .labelsHidden()
                        .frame(width: 135)
                        .disabled(model.isBusy)
                    }

                    if clamshellMinutes == 0 {
                        HStack(spacing: 6) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .font(.caption2)
                                .foregroundColor(.orange)
                            Text("Unlimited on battery may cause heat or battery drain if left inside a bag.")
                                .font(.caption2)
                                .foregroundColor(.orange)
                        }
                    }
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Ask about lid-closed mode when turning on")
                            .font(.body.weight(.medium))
                        Text("Show a confirmation prompt when turning Awake on if lid-closed mode is not already enabled")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Toggle("", isOn: Binding(
                        get: { !model.skipLidPromptOnTurnOn },
                        set: { model.skipLidPromptOnTurnOn = !$0 }
                    ))
                    .toggleStyle(.switch)
                    .labelsHidden()
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Keep Display Awake")
                            .font(.body.weight(.medium))
                        Text("Prevent display from dimming or sleeping while Awake is active (caffeinate -d)")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Toggle("", isOn: Binding(
                        get: { model.status?.displayAwakeEnabled == true },
                        set: { model.setDisplayAwake($0) }
                    ))
                    .toggleStyle(.switch)
                    .labelsHidden()
                    .disabled(model.isBusy)
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Run Automations Only on AC Power")
                            .font(.body.weight(.medium))
                        Text("Pause app and process rules automatically when unplugged from power")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Toggle("", isOn: Binding(
                        get: { model.status?.automationsACOnly == true },
                        set: { model.setAutomationsACOnly($0) }
                    ))
                    .toggleStyle(.switch)
                    .labelsHidden()
                    .disabled(model.isBusy)
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Global Shortcut (⌥⌘A)")
                            .font(.body.weight(.medium))
                        Text("Toggle Awake from any app without opening the menu bar (no Accessibility permission required)")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Toggle("", isOn: $model.globalHotKeyEnabled)
                        .toggleStyle(.switch)
                        .labelsHidden()
                }
                .padding(12)
                .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))
            }
        }
    }
}
