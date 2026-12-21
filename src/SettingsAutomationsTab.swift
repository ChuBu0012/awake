import AppKit
import SwiftUI

// MARK: - Automations Tab & Rule Builder Views
extension AwakeSettingsView {
    var automationsTabView: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Configured Automations")
                        .font(.headline)
                    Text("Rules that automatically keep your Mac awake")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
                Spacer()

                Button {
                    settingsState.appSearchText = ""
                    settingsState.addRuleTab = 0
                    settingsState.customProcessName = ""
                    settingsState.customProcessDisplayName = ""
                    settingsState.scanInstalledApps()
                    settingsState.showingAddRuleSheet = true
                } label: {
                    Label("Add Rule", systemImage: "plus")
                }
                .buttonStyle(.borderedProminent)
            }

            if let rules = model.status?.rules, !rules.isEmpty {
                VStack(spacing: 8) {
                    ForEach(rules, id: \.id) { rule in
                        let isAct = rule.active == true || model.status?.requests.contains(where: { $0.id == "rule:\(rule.id)" }) == true
                        let appOpen = rule.appOpen == true || isSettingsAppOpen(for: rule)
                        let statusCol = settingsRuleStatusColor(rule, isActive: isAct, isAppOpen: appOpen)
                        let resolvedAppPath = resolveAppPath(for: rule)
                        let canSwitchMode = (rule.bundleID?.isEmpty == false) && (resolvedAppPath != nil || rule.processNames?.isEmpty == false)

                        HStack(spacing: 12) {
                            Image(systemName: rule.kind == "app_open" ? "app.badge.checkmark" : "cpu")
                                .font(.title3)
                                .foregroundColor(isAct ? Color(red: 0.2, green: 0.78, blue: 0.35) : (rule.enabled ? .accentColor : .secondary))
                                .frame(width: 24)

                            VStack(alignment: .leading, spacing: 2) {
                                Text(rule.name)
                                    .font(.body.weight(.medium))
                                HStack(spacing: 6) {
                                    Text(settingsRuleSubtitle(rule))
                                        .font(.caption)
                                        .foregroundColor(.secondary)
                                    Circle()
                                        .fill(statusCol)
                                        .frame(width: 7, height: 7)
                                        .help(settingsRuleStatusTooltip(rule, isActive: isAct, isAppOpen: appOpen))
                                }
                            }
                            Spacer()

                            if canSwitchMode {
                                Picker("", selection: Binding(
                                    get: { rule.kind == "work_process" ? "work_process" : "app_open" },
                                    set: { newKind in
                                        if newKind != rule.kind {
                                            model.setRuleMode(ruleID: rule.id, kind: newKind, appPath: resolvedAppPath)
                                        }
                                    }
                                )) {
                                    Text("Working >5%").tag("work_process")
                                    Text("App is open").tag("app_open")
                                }
                                .labelsHidden()
                                .controlSize(.small)
                                .frame(width: 112)
                                .disabled(model.isBusy)
                            }

                            Button(rule.enabled ? "Pause" : "Resume") {
                                model.performRuleAction(rule.enabled ? "disable" : "enable", ruleID: rule.id)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .disabled(model.isBusy)

                            Button(role: .destructive) {
                                model.performRuleAction("remove", ruleID: rule.id)
                            } label: {
                                Image(systemName: "trash")
                                    .foregroundColor(.red)
                            }
                            .buttonStyle(.plain)
                            .padding(.leading, 4)
                            .disabled(model.isBusy)
                        }
                        .padding(10)
                        .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))
                    }
                }
            } else {
                VStack(spacing: 10) {
                    Image(systemName: "sparkles")
                        .font(.largeTitle)
                        .foregroundColor(.secondary)
                    Text("No automations configured yet.")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                    Text("Click 'Add Rule' above to configure automations.")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 40)
            }
        }
    }

    // MARK: - Add Rule Modal Sheet
    var addRuleSheetView: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Add Automation Rule")
                        .font(.headline)
                    Text("Keep your Mac awake automatically for apps or CLI processes.")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
                Spacer()
                Button {
                    settingsState.showingAddRuleSheet = false
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .foregroundColor(.secondary)
                        .font(.body)
                }
                .buttonStyle(.plain)
            }

            Picker("", selection: $settingsState.addRuleTab) {
                Text("Installed Apps").tag(0)
                Text("Custom Process").tag(1)
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            if settingsState.addRuleTab == 0 {
                installedAppsPickerContent
            } else {
                customProcessFormContent
            }

            Divider()

            HStack {
                if settingsState.addRuleTab == 0 {
                    Button("Choose from Finder…") {
                        settingsState.showingAddRuleSheet = false
                        onAddApp()
                    }
                    .buttonStyle(.link)
                    .font(.caption)
                }

                Spacer()

                Button("Cancel") {
                    settingsState.showingAddRuleSheet = false
                }
                .keyboardShortcut(.cancelAction)
            }
        }
        .padding(20)
        .frame(width: 490, height: 470)
    }

    private var installedAppsPickerContent: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Only when working (CPU > 5%)")
                        .font(.system(size: 12, weight: .medium))
                    Text(settingsState.newRuleSmartActive
                         ? "Tracks the app and all its helper processes; sleeps after 60s idle"
                         : "Keeps your Mac awake whenever this application is open")
                        .font(.system(size: 10))
                        .foregroundColor(.secondary)
                }
                Spacer()
                Toggle("", isOn: $settingsState.newRuleSmartActive)
                    .toggleStyle(.switch)
                    .labelsHidden()
                    .controlSize(.small)
            }
            .padding(10)
            .background(Color.primary.opacity(0.03), in: RoundedRectangle(cornerRadius: 8))

            // Search bar
            HStack {
                Image(systemName: "magnifyingglass")
                    .foregroundColor(.secondary)
                TextField("Search installed applications...", text: $settingsState.appSearchText)
                    .textFieldStyle(.plain)
                    .font(.system(size: 13))
                if !settingsState.appSearchText.isEmpty {
                    Button {
                        settingsState.appSearchText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .foregroundColor(.secondary)
                            .font(.caption)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(8)
            .background(Color(NSColor.controlBackgroundColor))
            .cornerRadius(8)
            .overlay(
                RoundedRectangle(cornerRadius: 8)
                    .stroke(Color.secondary.opacity(0.2), lineWidth: 1)
            )

            // Installed Applications List
            if settingsState.installedApps.isEmpty {
                VStack(spacing: 8) {
                    Spacer()
                    ProgressView()
                    Text("Scanning applications…")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    Spacer()
                }
                .frame(maxWidth: .infinity)
                .frame(height: 215)
            } else if settingsState.filteredInstalledApps.isEmpty {
                VStack(spacing: 8) {
                    Spacer()
                    Image(systemName: "questionmark.app.dashed")
                        .font(.largeTitle)
                        .foregroundColor(.secondary)
                    Text("No applications matching \"\(settingsState.appSearchText)\"")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                    Spacer()
                }
                .frame(maxWidth: .infinity)
                .frame(height: 215)
            } else {
                ScrollView {
                    LazyVStack(spacing: 4) {
                        ForEach(settingsState.filteredInstalledApps) { app in
                            Button {
                                model.addAppRule(
                                    name: app.name,
                                    bundleID: app.bundleID,
                                    appPath: app.path,
                                    smartActive: settingsState.newRuleSmartActive
                                )
                                settingsState.showingAddRuleSheet = false
                            } label: {
                                HStack(spacing: 12) {
                                    Image(nsImage: NSWorkspace.shared.icon(forFile: app.path))
                                        .resizable()
                                        .scaledToFit()
                                        .frame(width: 28, height: 28)

                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(app.name)
                                            .font(.system(size: 13, weight: .medium))
                                            .foregroundColor(.primary)
                                        Text(app.bundleID)
                                            .font(.system(size: 10, design: .monospaced))
                                            .foregroundColor(.secondary)
                                    }
                                    Spacer()
                                    Image(systemName: "plus.circle.fill")
                                        .font(.system(size: 16))
                                        .foregroundColor(.accentColor)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 8))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.vertical, 4)
                }
                .frame(height: 215)
            }
        }
    }

    private var customProcessFormContent: some View {
        let quickProcesses = ["node", "python3", "docker", "swift-frontend", "cargo", "go"]
        let trimmedProcess = settingsState.customProcessName.trimmingCharacters(in: .whitespacesAndNewlines)

        return VStack(alignment: .leading, spacing: 12) {
            Text("Watch an exact CLI or background process name with Smart Activity (CPU > 5%, 60s idle debounce).")
                .font(.caption)
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 4) {
                Text("Process Name")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                TextField("e.g. node, python3, docker", text: $settingsState.customProcessName)
                    .textFieldStyle(.roundedBorder)
            }

            VStack(alignment: .leading, spacing: 6) {
                Text("Quick fill")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                HStack(spacing: 6) {
                    ForEach(quickProcesses, id: \.self) { proc in
                        Button(proc) {
                            settingsState.customProcessName = proc
                            if settingsState.customProcessDisplayName.isEmpty {
                                settingsState.customProcessDisplayName = proc
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                    }
                }
            }

            VStack(alignment: .leading, spacing: 4) {
                Text("Display Name (optional)")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                TextField("e.g. Local Dev Server", text: $settingsState.customProcessDisplayName)
                    .textFieldStyle(.roundedBorder)
            }

            HStack {
                Spacer()
                Button("Add Process Rule") {
                    let displayName = settingsState.customProcessDisplayName.trimmingCharacters(in: .whitespacesAndNewlines)
                    model.addProcessRule(
                        name: displayName.isEmpty ? trimmedProcess : displayName,
                        processName: trimmedProcess
                    )
                    settingsState.showingAddRuleSheet = false
                }
                .buttonStyle(.borderedProminent)
                .disabled(trimmedProcess.isEmpty || model.isBusy)
            }
            .padding(.top, 4)

            Spacer()
        }
        .frame(height: 310, alignment: .top)
    }

    func resolveAppPath(for rule: AwakeStatus.Rule) -> String? {
        if let path = rule.appPath, !path.isEmpty {
            return path
        }
        if let bundleID = rule.bundleID, !bundleID.isEmpty {
            return NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundleID)?.path
        }
        return nil
    }

    func settingsRuleSubtitle(_ rule: AwakeStatus.Rule) -> String {
        if rule.kind == "app_open" {
            return "App is open"
        }
        if let procs = rule.processNames, !procs.isEmpty {
            return "Working >5% • \(procs.joined(separator: ", "))"
        }
        return "Working >5% (Smart Activity)"
    }

    func isSettingsAppOpen(for rule: AwakeStatus.Rule) -> Bool {
        SystemMonitor.isAppOpen(for: rule)
    }

    func settingsRuleStatusColor(_ rule: AwakeStatus.Rule, isActive: Bool, isAppOpen: Bool) -> Color {
        guard rule.enabled else { return .secondary.opacity(0.6) }
        if isActive {
            return Color(red: 0.2, green: 0.78, blue: 0.35)
        }
        if rule.kind == "work_process" && isAppOpen {
            return Color.orange
        }
        return .secondary.opacity(0.5)
    }

    func settingsRuleStatusTooltip(_ rule: AwakeStatus.Rule, isActive: Bool, isAppOpen: Bool) -> String {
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
}
